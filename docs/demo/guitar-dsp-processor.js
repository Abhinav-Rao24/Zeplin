'use strict';
/**
 * guitar-dsp-processor.js
 *
 * A fully self-contained AudioWorklet processor for real-time guitar chord
 * detection. NO imports, NO require() — all DSP logic is inline to satisfy
 * the AudioWorkletGlobalScope's strict module isolation requirement.
 *
 * Pipeline per audio block (128 samples @ 48kHz):
 *   1. Ring buffer accumulation
 *   2. Spectral flux onset detection
 *   3. 40ms strum-roll guard wait
 *   4. Gate 1: RMS energy threshold  (rejects dead strums, palm mutes)
 *   5. Gate 2: Spectral centroid      (rejects body knocks, pick clacks)
 *   6. Gate 3: Harmonic ratio         (rejects inharmonic noise bursts)
 *   7. YIN pitch detector on low-passed signal → bass F0
 *   8. 12-bin chromagram with tuning offset compensation
 *   9. Cosine similarity chord template matcher
 *  10. postMessage(ChordEvent) → main thread → LiveKit DataChannel
 */

// ─── Constants ───────────────────────────────────────────────────────────────
const SAMPLE_RATE = 48000;
const FFT_SIZE    = 2048;   // ~42.6 ms analysis window at 48kHz

// ─── Multi-resolution chroma bands ───────────────────────────────────────────
// One FFT per octave, each sized so a semitone spans at least two bins. A single
// 2048-point FFT at 48kHz has 23.4 Hz bins, while semitones below 330 Hz are 5
// to 19 Hz apart: the low half of the guitar collapses into a few bins, which is
// exactly where chord identity is decided. Measured on GuitarSet: the shipped
// templates score 0.190 root on the single-FFT chroma and 0.517 with these bands.
const MULTIRES_BANDS = [
  { fft: 16384, lo: 36, hi: 47 },  // C2-B2  65-131 Hz
  { fft:  8192, lo: 48, hi: 59 },  // C3-B3 131-262 Hz
  { fft:  4096, lo: 60, hi: 71 },  // C4-B4 262-523 Hz
  { fft:  2048, lo: 72, hi: 83 },  // C5-B5 523-1046 Hz
];
const MULTIRES_MAX_FFT = 16384;
const HOP_SIZE    = 512;    // ~10.7 ms hop between onset checks

// Onset detection
const ONSET_FLUX_MULTIPLIER = 1.5; // spike threshold = mean + N × std
const ONSET_GUARD_SAMPLES   = Math.round(0.040 * SAMPLE_RATE); // 40ms guard
const DEBOUNCE_SAMPLES      = Math.round(0.300 * SAMPLE_RATE); // 300ms debounce

// Gate thresholds (tunable via control messages from main thread)
let RMS_THRESHOLD_DBFS      = -45;  // Gate 1 (sensitive to acoustic guitars at 2-3ft)
let CENTROID_HZ_THRESHOLD   = 180;  // Gate 2 (rejects sub-bass body thuds)
let HARMONIC_RATIO_THRESHOLD = 0.35; // Gate 3 (polyphonic chromatic concentration)

// Chord match
const COSINE_MIN_CONFIDENCE = 0.50; // below this → ambiguous, discard

// ─── Chord Templates ─────────────────────────────────────────────────────────
// 12-bin binary chroma vectors. Pitch class indices: C=0 C#=1 D=2 D#=3 E=4
// F=5 F#=6 G=7 G#=8 A=9 A#=10 B=11
const CHORD_TEMPLATES_RAW = {
  'C_Major': [1,0,0,0,1,0,0,1,0,0,0,0], // C  E  G
  'G_Major': [0,0,1,0,0,0,0,1,0,0,0,1], // G  B  D
  'D_Major': [0,0,1,0,0,0,1,0,0,1,0,0], // D  F# A
  'E_Minor': [0,0,0,0,1,0,0,1,0,0,0,1], // E  G  B
  'A_Minor': [1,0,0,0,1,0,0,0,0,1,0,0], // A  C  E
  'E_Major': [0,0,0,0,1,0,0,0,1,0,0,1], // E  G# B
  'A_Major': [0,1,0,0,1,0,0,0,0,1,0,0], // A  C# E
  'D_Minor': [0,0,1,0,0,1,0,0,0,1,0,0], // D  F  A
};

// Chord root pitch classes for inversion detection
const CHORD_ROOTS = {
  'C_Major': 0, 'G_Major': 7, 'D_Major': 2,
  'E_Minor': 4, 'A_Minor': 9, 'E_Major': 4,
  'A_Major': 9, 'D_Minor': 2,
};

// Pre-normalize templates to unit vectors for cosine similarity
const TEMPLATES = {};
for (const [name, raw] of Object.entries(CHORD_TEMPLATES_RAW)) {
  const mag = Math.sqrt(raw.reduce((s, v) => s + v * v, 0));
  TEMPLATES[name] = new Float32Array(raw.map(v => v / mag));
}

const F_C0 = 16.3516; // frequency of MIDI note 0 (C0) in Hz

// ─── Radix-2 Cooley-Tukey FFT ─────────────────────────────────────────────
// In-place FFT on paired real/imaginary Float32Arrays.
// Input: real samples (imaginary zeroed). Output: complex spectrum in-place.
function fft(re, im) {
  const N = re.length;

  // Bit-reversal permutation
  for (let i = 1, j = 0; i < N; i++) {
    let bit = N >> 1;
    for (; j & bit; bit >>= 1) j ^= bit;
    j ^= bit;
    if (i < j) {
      let t = re[i]; re[i] = re[j]; re[j] = t;
          t = im[i]; im[i] = im[j]; im[j] = t;
    }
  }

  // Butterfly stages
  for (let len = 2; len <= N; len <<= 1) {
    const ang = (-2 * Math.PI) / len;
    const wRe = Math.cos(ang);
    const wIm = Math.sin(ang);
    for (let i = 0; i < N; i += len) {
      let curRe = 1, curIm = 0;
      const half = len >> 1;
      for (let j = 0; j < half; j++) {
        const uRe = re[i + j];
        const uIm = im[i + j];
        const vRe = re[i + j + half] * curRe - im[i + j + half] * curIm;
        const vIm = re[i + j + half] * curIm + im[i + j + half] * curRe;
        re[i + j]        = uRe + vRe;
        im[i + j]        = uIm + vIm;
        re[i + j + half] = uRe - vRe;
        im[i + j + half] = uIm - vIm;
        const newRe = curRe * wRe - curIm * wIm;
        curIm = curRe * wIm + curIm * wRe;
        curRe = newRe;
      }
    }
  }
}

// Compute magnitude spectrum from a real sample window.
// Applies a Hann window before FFT to reduce spectral leakage.
function magnitudeSpectrum(samples) {
  const N = FFT_SIZE;
  const re = new Float32Array(N);
  const im = new Float32Array(N);
  for (let i = 0; i < N; i++) {
    const w = 0.5 * (1 - Math.cos((2 * Math.PI * i) / (N - 1)));
    re[i] = samples[i] * w;
    // im[i] already 0
  }
  fft(re, im);
  const mag = new Float32Array(N >> 1);
  for (let i = 0; i < mag.length; i++) {
    mag[i] = Math.sqrt(re[i] * re[i] + im[i] * im[i]);
  }
  return mag;
}

// ─── Gate 1: RMS Energy ───────────────────────────────────────────────────
function computeRMS(samples) {
  let sum = 0;
  for (let i = 0; i < samples.length; i++) sum += samples[i] * samples[i];
  return Math.sqrt(sum / samples.length);
}
function toDBFS(rms) {
  return rms < 1e-10 ? -120 : 20 * Math.log10(rms);
}

// ─── Gate 2: Spectral Centroid ────────────────────────────────────────────
function computeSpectralCentroid(mag) {
  const binHz = SAMPLE_RATE / FFT_SIZE;
  let weightedSum = 0, totalMag = 0;
  for (let i = 0; i < mag.length; i++) {
    weightedSum += i * binHz * mag[i];
    totalMag    += mag[i];
  }
  return totalMag > 1e-10 ? weightedSum / totalMag : 0;
}

// ─── Gate 3: Polyphonic Chromatic Concentration & Harmonicity ─────────────
// For polyphonic guitar chords (C, G, D, Am, Em), energy is distributed across
// multiple fundamentals. We measure the concentration in the top 3 semitone bins
// (a clean triad concentrates >= 35% of chromatic energy, whereas noise is flat ~25%).
function computeHarmonicRatio(chroma) {
  const sorted = Array.from(chroma).sort((a, b) => b - a);
  const top3 = sorted[0] + sorted[1] + sorted[2];
  const total = sorted.reduce((s, v) => s + v, 0);
  return total > 1e-6 ? top3 / total : 0;
}

// ─── Low-Pass Filter (FIR moving average, ~350Hz cutoff) ─────────────────
function lowPassFilter(samples, cutoffHz) {
  const M   = Math.max(1, Math.round(SAMPLE_RATE / (2 * cutoffHz)));
  const out = new Float32Array(samples.length);
  let   sum = 0;
  for (let i = 0; i < samples.length; i++) {
    sum += samples[i];
    if (i >= M) sum -= samples[i - M];
    out[i] = sum / Math.min(i + 1, M);
  }
  return out;
}

// ─── YIN Pitch Detector ───────────────────────────────────────────────────
// Detects monophonic fundamental frequency. Used on the low-passed (< 400Hz)
// signal to extract the bass string's F0 for root/inversion identification.
function yinPitch(samples, minHz, maxHz) {
  const minPeriod = Math.floor(SAMPLE_RATE / maxHz);
  const maxPeriod = Math.min(Math.floor(SAMPLE_RATE / minHz), samples.length >> 1);

  // Step 1 — Difference function
  const diff = new Float32Array(maxPeriod + 1);
  for (let tau = 1; tau <= maxPeriod; tau++) {
    let s = 0;
    const limit = samples.length - maxPeriod;
    for (let i = 0; i < limit; i++) {
      const delta = samples[i] - samples[i + tau];
      s += delta * delta;
    }
    diff[tau] = s;
  }

  // Step 2 — Cumulative mean normalized difference
  const cmnd = new Float32Array(maxPeriod + 1);
  cmnd[0] = 1;
  let runSum = 0;
  for (let tau = 1; tau <= maxPeriod; tau++) {
    runSum   += diff[tau];
    cmnd[tau] = runSum > 0 ? (diff[tau] * tau) / runSum : 1;
  }

  // Step 3 — First dip below threshold
  const YIN_THRESHOLD = 0.15;
  for (let tau = minPeriod; tau <= maxPeriod; tau++) {
    if (cmnd[tau] < YIN_THRESHOLD) {
      // Step 4 — Parabolic interpolation
      if (tau + 1 <= maxPeriod) {
        const s0 = cmnd[tau - 1], s1 = cmnd[tau], s2 = cmnd[tau + 1];
        const denom = 2 * (2 * s1 - s2 - s0);
        const frac  = denom !== 0 ? (s2 - s0) / denom : 0;
        return SAMPLE_RATE / (tau + frac);
      }
      return SAMPLE_RATE / tau;
    }
  }
  return -1; // no pitch found
}

// ─── Note Naming ──────────────────────────────────────────────────────────
const NOTE_NAMES = ['C','C#','D','D#','E','F','F#','G','G#','A','A#','B'];

function hzToNoteName(hz) {
  if (hz <= 0) return 'unknown';
  const midi   = Math.round(12 * Math.log2(hz / 440) + 69);
  const octave = Math.floor(midi / 12) - 1;
  const note   = NOTE_NAMES[((midi % 12) + 12) % 12];
  return `${note}${octave}`;
}

function hzToPitchClass(hz) {
  if (hz <= 0) return -1;
  const midi = Math.round(12 * Math.log2(hz / 440) + 69);
  return ((midi % 12) + 12) % 12;
}

// ─── 12-Bin Chromagram ────────────────────────────────────────────────────
// Maps FFT magnitude spectrum to 12 pitch classes with tuning correction.
function computeChroma(mag, tuningOffsetCents) {
  const chroma = new Float32Array(12);
  const binHz  = SAMPLE_RATE / FFT_SIZE;
  const minBin = Math.ceil(70   / binHz);  // ~70 Hz (low E string is 82.4 Hz)
  const maxBin = Math.floor(1400 / binHz); // ~1400 Hz (core fundamentals & musical overtones)

  // Calculate local noise floor in analysis band
  let sumMag = 0;
  for (let i = minBin; i < maxBin && i < mag.length; i++) sumMag += mag[i];
  const noiseFloor = (sumMag / (maxBin - minBin)) * 0.6;

  for (let i = minBin; i < maxBin && i < mag.length; i++) {
    const m = mag[i];
    if (m < noiseFloor) continue; // suppress diffuse room noise floor
    const rawHz  = i * binHz;
    // Apply tuning offset: shift frequency as if the guitar were in standard pitch
    const adjHz  = rawHz * Math.pow(2, -tuningOffsetCents / 1200);
    if (adjHz <= 0) continue;
    const pc     = Math.round(12 * Math.log2(adjHz / F_C0)) % 12;
    const pcSafe = ((pc % 12) + 12) % 12;
    chroma[pcSafe] += m * m; // energy accumulation
  }

  // L2 normalize
  let norm = 0;
  for (let i = 0; i < 12; i++) norm += chroma[i] * chroma[i];
  norm = Math.sqrt(norm);
  if (norm > 1e-10) for (let i = 0; i < 12; i++) chroma[i] /= norm;
  return chroma;
}

const CHORD_EVENT_VERSION = 3;
const OPEN_STRING_FREQS = [82.41, 110.00, 146.83, 196.00, 246.94, 329.63]; // low E2 -> high e4

// ─── Per-String Raw Spectral Measurements ──────────────────────────────────
// Computes normalized fundamental band energy, harmonic-to-broadband buzz ratio,
// and broadband energy per string at open_freq * 2^(fret/12).
// Emits raw measurements only — no verdicts, no chord library.
function computePerStringMetrics(mag, targetFrets, tuningOffsetCents) {
  const binHz = SAMPLE_RATE / FFT_SIZE;
  const minTotalBin = Math.ceil(70 / binHz);
  const maxTotalBin = Math.min(mag.length - 1, Math.floor(4000 / binHz));

  let totalEnergy = 0;
  for (let i = minTotalBin; i <= maxTotalBin; i++) {
    totalEnergy += mag[i] * mag[i];
  }
  const denomTotal = totalEnergy + 1e-12;

  const bandEnergies = new Array(6).fill(0);
  const buzzRatios = new Array(6).fill(0);
  const broadbandEnergies = new Array(6).fill(0);

  const tuningFactor = Math.pow(2, (tuningOffsetCents || 0) / 1200);

  for (let s = 0; s < 6; s++) {
    const fret = targetFrets && targetFrets.length === 6 ? targetFrets[s] : 0;
    if (fret < 0) {
      continue; // unplayed/muted string in current shape
    }
    const f0 = OPEN_STRING_FREQS[s] * Math.pow(2, fret / 12) * tuningFactor;

    // 1. Fundamental band energy around f0 (±6% or at least ±1 bin)
    const centerBin = Math.round(f0 / binHz);
    const halfSpan = Math.max(1, Math.round((f0 * 0.06) / binHz));
    const loF0 = Math.max(1, centerBin - halfSpan);
    const hiF0 = Math.min(mag.length - 1, centerBin + halfSpan);
    let fundEnergy = 0;
    for (let i = loF0; i <= hiF0; i++) {
      fundEnergy += mag[i] * mag[i];
    }

    // 2. Broadband energy in [0.85*f0 .. min(4.5*f0, 4000Hz)] and harmonic energy in h=1..4
    const bbLo = Math.max(1, Math.floor((f0 * 0.85) / binHz));
    const bbHi = Math.min(maxTotalBin, Math.ceil((f0 * 4.5) / binHz));
    let broadbandEnergy = 0;
    for (let i = bbLo; i <= bbHi; i++) {
      broadbandEnergy += mag[i] * mag[i];
    }

    let harmonicEnergy = 0;
    for (let h = 1; h <= 4; h++) {
      const fh = f0 * h;
      if (fh > 4000) break;
      const hCenter = Math.round(fh / binHz);
      const hSpan = Math.max(1, Math.round((fh * 0.05) / binHz));
      const hLo = Math.max(bbLo, hCenter - hSpan);
      const hHi = Math.min(bbHi, hCenter + hSpan);
      for (let i = hLo; i <= hHi; i++) {
        harmonicEnergy += mag[i] * mag[i];
      }
    }
    if (harmonicEnergy > broadbandEnergy) {
      harmonicEnergy = broadbandEnergy;
    }

    bandEnergies[s] = Math.round((fundEnergy / denomTotal) * 10000) / 10000;
    buzzRatios[s] = Math.round((harmonicEnergy / (broadbandEnergy + 1e-12)) * 10000) / 10000;
    broadbandEnergies[s] = Math.round((broadbandEnergy / denomTotal) * 10000) / 10000;
  }

  return { bandEnergies, buzzRatios, broadbandEnergies };
}

// ─── Chord Template Matcher ───────────────────────────────────────────────
function matchChord(chroma) {
  let bestName = 'Unknown', bestScore = -1;
  let secondName = '', secondScore = -1;
  for (const [name, template] of Object.entries(TEMPLATES)) {
    let dot = 0;
    for (let i = 0; i < 12; i++) dot += chroma[i] * template[i];
    if (dot > bestScore) {
      // Demote the previous best rather than tracking scores separately.
      secondName = bestName; secondScore = bestScore;
      bestScore = dot; bestName = name;
    } else if (dot > secondScore) {
      secondScore = dot; secondName = name;
    }
  }
  return { chord: bestName, confidence: bestScore, runnerUp: secondName, runnerUpScore: secondScore };
}

// Normalizes a chroma vector so its largest bin is 1.0, for transport.
// The matcher works on the normalized vector; sending it lets the UI show the
// pitch classes that actually rang instead of only the winning chord name.
function normalizedChroma(chroma) {
  let max = 0;
  for (let i = 0; i < 12; i++) if (chroma[i] > max) max = chroma[i];
  const out = new Array(12);
  for (let i = 0; i < 12; i++) out[i] = max > 0 ? Math.round((chroma[i] / max) * 1000) / 1000 : 0;
  return out;
}

// ─── Main AudioWorklet Processor ─────────────────────────────────────────
class GuitarDSPProcessor extends AudioWorkletProcessor {
  constructor(options) {
    super(options);

    // Ring buffer — 4× FFT window for onset + analysis without reallocation
    this._buf     = new Float32Array(MULTIRES_MAX_FFT * 2);
    this._head    = 0;  // write position in ring buffer
    this._filled  = 0;  // total samples written (capped at buf.length)

    // Onset state
    this._prevMag       = null;
    this._fluxHistory   = [];          // rolling flux values for adaptive threshold
    this._onsetPending  = false;
    this._samplesAfterOnset = 0;
    this._lastOnsetMs   = 0;
    this._eventSeq      = 0;

    // Debounce: ignore chord events within 300ms of the last one
    this._samplesSinceLastChord = DEBOUNCE_SAMPLES; // start allowing
    this._samplesSincePeriodicCheck = 0;

    // Tuning calibration & target shape frets (updated from Go/UI, no chord library here)
    this._tuningOffsetCents = 0;
    this._isCalibrating     = false;
    this._targetFrets       = [0, 0, 0, 0, 0, 0];

    // Agent state awareness (Speaker bleed prevention)
    this._isAgentSpeaking   = false;

    // Open speech window from the server's VAD. While open, nothing is emitted.
    this._speechActive      = false;

    // Preallocated scratch for the multi-resolution chroma: no allocation in
    // the per-frame path, and one Hann table per band reused forever.
    this._chroma    = new Float32Array(12);
    this._mrBands   = MULTIRES_BANDS.map((b) => ({
      fft: b.fft,
      lo:  b.lo,
      hi:  b.hi,
      re:  new Float32Array(b.fft),
      im:  new Float32Array(b.fft),
      win: (() => {
        const w = new Float32Array(b.fft);
        for (let i = 0; i < b.fft; i++) w[i] = 0.5 * (1 - Math.cos((2 * Math.PI * i) / (b.fft - 1)));
        return w;
      })(),
    }));

    // Listen for control messages from the main thread
    this.port.onmessage = (e) => {
      const msg = e.data;
      switch (msg.type) {
        case 'set_agent_state':
          this._isAgentSpeaking = (msg.state === 'speaking');
          break;
        case 'set_speech_active':
          this._speechActive = !!msg.active;
          if (this._speechActive) {
            this._onsetPending = false;
            this._prevMag = null;
            this._fluxHistory.length = 0;
          }
          break;
        case 'set_tuning_offset':
          this._tuningOffsetCents = msg.offsetCents || 0;
          break;
        case 'set_target_frets':
          if (Array.isArray(msg.frets) && msg.frets.length === 6) {
            this._targetFrets = msg.frets;
          }
          break;
        case 'set_rms_threshold':
          RMS_THRESHOLD_DBFS = msg.value;
          break;
        case 'start_calibration':
          this._isCalibrating = true;
          break;
        case 'stop_calibration':
          this._isCalibrating = false;
          break;
      }
    };
  }

  // process() is called every 128 samples (~2.67ms at 48kHz).
  // Must return true to keep the processor alive.
  process(inputs, outputs) {
    const channel = inputs[0]?.[0];
    if (!channel || channel.length === 0) return true;

    const outChannel = outputs?.[0]?.[0];
    if (outChannel) {
      outChannel.set(channel);
    }

    const n = channel.length; // typically 128

    // Write samples into the ring buffer
    for (let i = 0; i < n; i++) {
      this._buf[this._head % this._buf.length] = channel[i];
      this._head++;
    }
    this._filled = Math.min(this._filled + n, this._buf.length);

    // Wait until we have a full FFT window before doing any analysis
    if (this._filled < FFT_SIZE) return true;

    this._samplesSinceLastChord += n;
    this._samplesSincePeriodicCheck += n;

    // ── Speech window suppression ─────────────────────────────────────────
    // The server's VAD owns the question "is he talking?". While a speech
    // window is open nothing here may emit: a talking voice is not a strum, and
    // the detector's own spectral gates were measured not to separate the two
    // (flatness, rise, bass drift and chroma stability all overlap on real
    // speech and real guitar). Onset state is cleared so the first strum after
    // speech is judged from a clean history instead of a half-built onset.
    if (this._speechActive) {
      this._prevMag = null;
      this._onsetPending = false;
      this._fluxHistory.length = 0;
      return true;
    }

    // Extract current analysis window from the ring buffer
    const win = this._extractWindow(FFT_SIZE);
    const mag = magnitudeSpectrum(win);

    // ── Onset Detection (Spectral Flux, half-wave rectified) ─────────────
    if (this._prevMag !== null && !this._onsetPending) {
      let flux = 0;
      for (let i = 0; i < mag.length; i++) {
        const d = mag[i] - this._prevMag[i];
        if (d > 0) flux += d;
      }

      this._fluxHistory.push(flux);
      if (this._fluxHistory.length > 60) this._fluxHistory.shift();

      if (this._fluxHistory.length >= 10) {
        const mean = this._fluxHistory.reduce((s, v) => s + v, 0) / this._fluxHistory.length;
        const vari = this._fluxHistory.reduce((s, v) => s + (v - mean) ** 2, 0) / this._fluxHistory.length;
        const threshold = mean + ONSET_FLUX_MULTIPLIER * Math.sqrt(vari);

        if (flux > threshold) {
          this._onsetPending      = true;
          this._samplesAfterOnset = 0;
          this._lastOnsetMs       = Math.round(currentTime * 1000);
        }
      }
    }

    // ── Guard Period ──────────────────────────────────────────────────────
    if (this._onsetPending) {
      this._samplesAfterOnset += n;
      if (this._samplesAfterOnset >= ONSET_GUARD_SAMPLES) {
        this._onsetPending = false;
        this._samplesSincePeriodicCheck = 0;
        // Re-extract window at the guard-elapsed point for a clean analysis
        const analysisWin = this._extractWindow(FFT_SIZE);
        const analysisMag = magnitudeSpectrum(analysisWin);
        this._runAnalysis(analysisWin, analysisMag, this._lastOnsetMs);
      }
    } else if (this._samplesSincePeriodicCheck >= Math.round(0.150 * SAMPLE_RATE)) {
      // ── Continuous Periodic Evaluation (150ms cadence) ──────────────────
      // Evaluates sustained resonance, YouTube chords, and fingerpicked chords
      // even when there is no sharp percussive pick transient.
      this._samplesSincePeriodicCheck = 0;
      if (this._samplesSinceLastChord >= DEBOUNCE_SAMPLES) {
        this._runAnalysis(win, mag, Math.round(currentTime * 1000));
      }
    }

    this._prevMag = mag;
    return true;
  }

  // Multi-resolution chroma: one FFT per octave, sized so a semitone spans at
  // least two bins, energies summed over half-semitone bands and folded to the
  // twelve pitch classes. All buffers are preallocated in the constructor.
  _computeChroma() {
    const chroma = this._chroma;
    chroma.fill(0);
    const bufLen = this._buf.length;
    const tune = Math.pow(2, this._tuningOffsetCents / 1200);

    for (let bi = 0; bi < this._mrBands.length; bi++) {
      const band = this._mrBands[bi];
      const size = band.fft;
      const start = this._head - size;
      for (let i = 0; i < size; i++) {
        const idx = ((start + i) % bufLen + bufLen) % bufLen;
        const sample = (start + i) >= 0 ? this._buf[idx] : 0;
        band.re[i] = sample * band.win[i];
        band.im[i] = 0;
      }
      fft(band.re, band.im);

      const binHz = SAMPLE_RATE / size;
      const halfBins = size >> 1;
      for (let midi = band.lo; midi <= band.hi; midi++) {
        const f = 440 * Math.pow(2, (midi - 69) / 12) * tune;
        const lo = f * Math.pow(2, -0.5 / 12);
        const hi = f * Math.pow(2, 0.5 / 12);
        let b0 = Math.max(1, Math.floor(lo / binHz));
        let b1 = Math.min(halfBins - 1, Math.ceil(hi / binHz));
        if (b1 <= b0) {
          b0 = Math.max(1, Math.min(halfBins - 2, Math.round(f / binHz)));
          b1 = b0 + 1;
        }
        let energy = 0;
        for (let k = b0; k <= b1; k++) {
          energy += band.re[k] * band.re[k] + band.im[k] * band.im[k];
        }
        chroma[midi % 12] += energy;
      }
    }

    let norm = 0;
    for (let i = 0; i < 12; i++) norm += chroma[i] * chroma[i];
    norm = Math.sqrt(norm);
    if (norm > 1e-9) {
      for (let i = 0; i < 12; i++) chroma[i] /= norm;
    } else {
      chroma.fill(0);
    }
    return chroma;
  }

  _extractWindow(size) {
    const win   = new Float32Array(size);
    const bufLen = this._buf.length;
    const start  = this._head - size;
    for (let i = 0; i < size; i++) {
      win[i] = this._buf[((start + i) % bufLen + bufLen) % bufLen];
    }
    return win;
  }

  _runAnalysis(win, mag, onsetMs) {
    // Debounce: skip if a chord event fired too recently
    if (this._samplesSinceLastChord < DEBOUNCE_SAMPLES) return;

    // ── Gate 1: RMS Energy & Speaker Bleed Rejection ─────────────────────
    const rms  = computeRMS(win);
    const dbfs = toDBFS(rms);

    // If agent is speaking, elevate minimum RMS threshold by +12dB to reject
    // synthesized speech acoustics from laptop speakers leaking into the microphone.
    // Genuine guitar pick attacks easily produce > -26 dBFS, whereas speaker bleed is typically < -32 dBFS.
    const effectiveRmsThreshold = this._isAgentSpeaking ? Math.max(RMS_THRESHOLD_DBFS + 12, -26) : RMS_THRESHOLD_DBFS;
    if (dbfs < effectiveRmsThreshold) return; // speaker bleed / dead strum / finger lift

    // ── Gate 2: Spectral Centroid ─────────────────────────────────────────
    const centroid = computeSpectralCentroid(mag);
    if (centroid < CENTROID_HZ_THRESHOLD) return; // body knock / thud

    // ── Bass F0 via YIN on low-passed signal ─────────────────────────────
    const lowPassed = lowPassFilter(win, 400);
    const bassHz    = yinPitch(lowPassed, 70, 420);

    // ── Chromagram ────────────────────────────────────────────────────────
    // Multi-resolution, not the single 2048-point FFT: see MULTIRES_BANDS.
    const chroma = this._computeChroma();

    // ── Gate 3: Polyphonic Chromatic Concentration ─────────────────────────
    const harmRatio = computeHarmonicRatio(chroma);
    // While agent speaks, require slightly stronger concentration to reject speech leakage
    const effectiveHarmonicThreshold = this._isAgentSpeaking ? 0.45 : HARMONIC_RATIO_THRESHOLD;
    if (harmRatio < effectiveHarmonicThreshold) return; // inharmonic noise burst / speech plosive

    // ── Chord Match ───────────────────────────────────────────────────────
    const { chord, confidence, runnerUp, runnerUpScore } = matchChord(chroma);
    if (confidence < COSINE_MIN_CONFIDENCE) return; // ambiguous

    // ── Inversion Detection ───────────────────────────────────────────────
    const bassNote      = hzToNoteName(bassHz);
    const bassPC        = hzToPitchClass(bassHz);
    const chordRootPC   = CHORD_ROOTS[chord] ?? -1;
    const isInversion   = bassHz > 0 && chordRootPC >= 0 && bassPC !== chordRootPC;

    // ── Calibration Mode ──────────────────────────────────────────────────
    if (this._isCalibrating && bassHz > 0) {
      this.port.postMessage({
        event: 'calibration_f0',
        hz:    Math.round(bassHz * 10) / 10,
        note:  bassNote,
      });
      this._samplesSinceLastChord = 0;
      return;
    }

    // ── Emit Chord Event ──────────────────────────────────────────────────
    this._samplesSinceLastChord = 0;
    this._eventSeq++;

    const { bandEnergies, buzzRatios, broadbandEnergies } = computePerStringMetrics(
      mag,
      this._targetFrets,
      this._tuningOffsetCents
    );

    this.port.postMessage({
      version:                 CHORD_EVENT_VERSION,
      event_id:                `evt_${this._eventSeq}`,
      event:                   'chord_detected',
      onset_ms:                onsetMs > 0 ? onsetMs : Math.round(currentTime * 1000),
      timestamp_ms:            Math.round(currentTime * 1000),
      detected_chord:          chord,
      bass_note:               bassNote,
      bass_hz:                 Math.round(bassHz * 10) / 10,
      confidence:              Math.round(confidence * 1000) / 1000,
      runner_up_chord:         runnerUp,
      runner_up_score:         Math.round(Math.max(runnerUpScore, 0) * 1000) / 1000,
      chroma:                  normalizedChroma(chroma),
      inversion:               isInversion,
      tuning_offset_cents:     Math.round(this._tuningOffsetCents * 10) / 10,
      rms_dbfs:                Math.round(dbfs * 10) / 10,
      spectral_centroid_hz:    Math.round(centroid),
      harmonic_ratio:          Math.round(harmRatio * 100) / 100,
      string_band_energy:      bandEnergies,
      string_buzz_ratio:       buzzRatios,
      string_broadband_energy: broadbandEnergies,
    });
  }
}

registerProcessor('guitar-dsp-processor', GuitarDSPProcessor);
