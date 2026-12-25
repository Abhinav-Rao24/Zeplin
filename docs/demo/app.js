// Zeplin chord detector test bench. Runs the shipped AudioWorklet in the page and
// measures it three ways: microphone, audio file, synthesised reference chords.
// No network calls except fetching the bundled clip.

const NOTES = ['C', 'C#', 'D', 'D#', 'E', 'F', 'F#', 'G', 'G#', 'A', 'A#', 'B'];

// Open-string voicings, low string first, in Hz.
const OPEN_CHORDS = {
  'C_Major':  [130.81, 164.81, 196.00, 261.63, 329.63],
  'G_Major':  [98.00, 123.47, 146.83, 196.00, 246.94, 392.00],
  'D_Major':  [146.83, 220.00, 293.66, 369.99],
  'E_Minor':  [82.41, 123.47, 164.81, 196.00, 246.94, 329.63],
  'A_Minor':  [110.00, 164.81, 220.00, 261.63, 329.63],
  'E_Major':  [82.41, 123.47, 164.81, 207.65, 246.94, 329.63],
  'A_Major':  [110.00, 164.81, 220.00, 277.18, 329.63],
  'D_Minor':  [146.83, 220.00, 293.66, 349.23],
};

const el = (id) => document.getElementById(id);
const state = {
  ctx: null, node: null, input: null, analyser: null,
  micStream: null, micSource: null, speechActive: false,
  capturing: null, lastEvent: null,
};

const chromaCells = NOTES.map((n) => {
  const cell = document.createElement('div');
  const bar = document.createElement('span');
  const label = document.createElement('small');
  label.textContent = n;
  cell.append(bar, label);
  el('chroma').appendChild(cell);
  return bar;
});

const expectedSelect = el('expected');
for (const name of Object.keys(OPEN_CHORDS)) {
  const option = document.createElement('option');
  option.value = name;
  option.textContent = `expected chord: ${name.replace('_', ' ')}`;
  expectedSelect.appendChild(option);
}

function log(line) {
  const box = el('log');
  const stamp = new Date().toLocaleTimeString();
  box.innerHTML = `<div>${stamp} ${line}</div>` + box.innerHTML;
  while (box.childElementCount > 60) box.removeChild(box.lastChild);
}

async function ensureGraph() {
  if (!state.ctx) {
    state.ctx = new AudioContext({ sampleRate: 48000, latencyHint: 'interactive' });
    await state.ctx.audioWorklet.addModule('./guitar-dsp-processor.js');
    state.node = new AudioWorkletNode(state.ctx, 'guitar-dsp-processor', {
      numberOfOutputs: 1, outputChannelCount: [1],
    });
    state.input = state.ctx.createGain();
    state.analyser = state.ctx.createAnalyser();
    state.analyser.fftSize = 2048;
    state.input.connect(state.analyser);
    state.input.connect(state.node);
    const sink = state.ctx.createGain();
    sink.gain.value = 0;
    state.node.connect(sink).connect(state.ctx.destination);
    state.node.port.onmessage = (event) => handleWorkletMessage(event.data);
    log(`audio graph ready at ${state.ctx.sampleRate} Hz`);
    requestAnimationFrame(drawMeter);
  }
  if (state.ctx.state === 'suspended') await state.ctx.resume();
}

function handleWorkletMessage(msg) {
  if (!msg || msg.event !== 'chord_detected') return;
  state.lastEvent = msg;
  el('chord').textContent = (msg.detected_chord || '').replace('_', ' ');
  el('meta').textContent =
    `confidence ${msg.confidence} · centroid ${msg.spectral_centroid_hz} Hz · harmonic ${msg.harmonic_ratio} · ${msg.rms_dbfs} dBFS`;
  if (Array.isArray(msg.chroma)) {
    msg.chroma.forEach((v, i) => { chromaCells[i].style.height = `${Math.round(v * 84)}px`; });
  }
  if (state.capturing) state.capturing.push({ t: performance.now(), chord: msg.detected_chord, conf: msg.confidence });
}

// ─── live input meter ────────────────────────────────────────────────────────
const meterBuf = new Float32Array(2048);
function drawMeter() {
  if (state.analyser) {
    state.analyser.getFloatTimeDomainData(meterBuf);
    let sum = 0;
    let peak = 0;
    for (let i = 0; i < meterBuf.length; i++) {
      const v = meterBuf[i];
      sum += v * v;
      if (Math.abs(v) > peak) peak = Math.abs(v);
    }
    const rms = Math.sqrt(sum / meterBuf.length);
    const dbfs = rms < 1e-8 ? -120 : 20 * Math.log10(rms);
    const pct = Math.max(0, Math.min(100, ((dbfs + 80) / 80) * 100));
    el('meterBar').style.width = `${pct}%`;
    el('meterText').textContent = `input level: ${dbfs.toFixed(1)} dBFS RMS, peak ${(20 * Math.log10(peak || 1e-8)).toFixed(1)} dBFS`;
  }
  requestAnimationFrame(drawMeter);
}

// ─── microphone ──────────────────────────────────────────────────────────────
async function startMic() {
  await ensureGraph();
  state.micStream = await navigator.mediaDevices.getUserMedia({
    audio: {
      echoCancellation: false,
      noiseSuppression: false,
      autoGainControl: false,
      sampleRate: 48000,
      channelCount: 1,
    },
  });
  state.micSource = state.ctx.createMediaStreamSource(state.micStream);
  state.micSource.connect(state.input);
  const track = state.micStream.getAudioTracks()[0];
  const s = track.getSettings ? track.getSettings() : {};
  el('micSettings').textContent =
    `applied by the browser: echoCancellation=${s.echoCancellation}, noiseSuppression=${s.noiseSuppression}, ` +
    `autoGainControl=${s.autoGainControl}, ${s.sampleRate || '?'} Hz`;
  el('mic').textContent = 'Stop microphone';
  log('microphone connected with processing disabled');
}

async function stopMic() {
  if (state.micSource) { state.micSource.disconnect(); state.micSource = null; }
  if (state.micStream) { state.micStream.getTracks().forEach((t) => t.stop()); state.micStream = null; }
  el('mic').textContent = 'Start microphone';
  el('micSettings').textContent = 'not started';
  log('microphone stopped');
}

// ─── playback helpers ────────────────────────────────────────────────────────
function makeChordBuffer(name) {
  const strings = OPEN_CHORDS[name];
  const sr = state.ctx.sampleRate;
  const seconds = 2.0;
  const buffer = state.ctx.createBuffer(1, Math.floor(sr * seconds), sr);
  const data = buffer.getChannelData(0);
  strings.forEach((f, stringIndex) => {
    const offset = Math.floor(sr * 0.035 * stringIndex); // strum across the strings
    for (let k = 1; k <= 6; k++) {
      const amp = 0.13 / Math.pow(k, 1.2);
      for (let i = offset; i < data.length; i++) {
        const t = (i - offset) / sr;
        data[i] += amp * Math.exp(-2.2 * t) * Math.sin(2 * Math.PI * f * k * t);
      }
    }
  });
  return buffer;
}

function makeNoiseBuffer(seconds) {
  const sr = state.ctx.sampleRate;
  const buffer = state.ctx.createBuffer(1, Math.floor(sr * seconds), sr);
  const data = buffer.getChannelData(0);
  for (let i = 0; i < data.length; i++) data[i] = (Math.random() * 2 - 1) * 0.004;
  return buffer;
}

// One playback at a time. Two overlapping runs used to clear each other's event
// capture, which read as "0 windows" when a button was clicked twice.
let runLock = Promise.resolve();

function playThrough(buffer, options = {}) {
  runLock = runLock.then(() => playOnce(buffer, options), () => playOnce(buffer, options));
  return runLock;
}

// Plays a buffer into the worklet, optionally through a model of a phone speaker
// into a laptop microphone: band-limited, attenuated, with room noise.
async function playOnce(buffer, { speakerSim = false } = {}) {
  await ensureGraph();
  const ctx = state.ctx;
  const src = ctx.createBufferSource();
  src.buffer = buffer;

  let tail = src;
  if (speakerSim) {
    const highpass = ctx.createBiquadFilter();
    highpass.type = 'highpass';
    highpass.frequency.value = 320;   // phone speakers carry almost nothing below this
    const lowpass = ctx.createBiquadFilter();
    lowpass.type = 'lowpass';
    lowpass.frequency.value = 3800;
    const attenuation = ctx.createGain();
    attenuation.gain.value = 0.12;    // quiet, as a speaker across a desk arrives
    src.connect(highpass).connect(lowpass).connect(attenuation);
    tail = attenuation;
  }
  tail.connect(state.input);

  const noise = ctx.createBufferSource();
  noise.buffer = makeNoiseBuffer(buffer.duration + 0.5);
  const noiseGain = ctx.createGain();
  noiseGain.gain.value = speakerSim ? 1 : 0;
  noise.connect(noiseGain).connect(state.input);
  noise.start();

  const captured = [];
  const previousCapture = state.capturing;
  state.capturing = captured;
  src.start();
  await new Promise((r) => setTimeout(r, buffer.duration * 1000 + 400));
  state.capturing = previousCapture;
  try { noise.stop(); } catch (e) { /* already stopped */ }
  src.disconnect();
  return captured;
}

function summarise(events, expected) {
  const windows = events.length;
  const agree = expected ? events.filter((e) => e.chord === expected).length : 0;
  const meanConf = windows ? events.reduce((s, e) => s + e.conf, 0) / windows : 0;
  return {
    windows,
    agree,
    agreement: windows ? agree / windows : 0,
    meanConf,
  };
}

function renderResults(title, rows) {
  const header = '<tr><th>expected</th><th>heard</th><th class="num">windows</th><th class="num">agreed</th><th class="num">agreement</th><th class="num">mean conf</th></tr>';
  const body = rows.map((r) => {
    const ok = r.windows > 0 && r.agreement >= 0.5;
    return `<tr><td>${r.expected || '—'}</td><td>${r.heard || '—'}</td>` +
      `<td class="num">${r.windows}</td><td class="num">${r.agree}</td>` +
      `<td class="num ${ok ? 'good' : 'bad'}">${(r.agreement * 100).toFixed(0)}%</td>` +
      `<td class="num">${r.meanConf.toFixed(2)}</td></tr>`;
  }).join('');
  el('results').innerHTML = `<table>${header}${body}</table>`;
  el('summary').textContent = title;
}

// ─── reference chords ───────────────────────────────────────────────────────
async function runReferenceTest() {
  await ensureGraph();
  const rows = [];
  for (const name of Object.keys(OPEN_CHORDS)) {
    const events = await playThrough(makeChordBuffer(name));
    const s = summarise(events, name);
    const counts = {};
    for (const e of events) counts[e.chord] = (counts[e.chord] || 0) + 1;
    const heard = Object.keys(counts).sort((a, b) => counts[b] - counts[a])[0] || '—';
    rows.push({ expected: name.replace('_', ' '), heard: heard.replace('_', ' '), ...s });
    log(`reference ${name}: ${events.length} windows, most heard ${heard}`);
  }
  const total = rows.reduce((s, r) => s + r.windows, 0);
  const agree = rows.reduce((s, r) => s + r.agree, 0);
  renderResults(`Reference chords: ${agree}/${total} windows agreed (${total ? ((agree / total) * 100).toFixed(0) : 0}%)`, rows);
  return rows;
}

// ─── file / clip ────────────────────────────────────────────────────────────
async function runBufferTest(buffer, label) {
  await ensureGraph();
  const expected = expectedSelect.value || null;
  const speakerSim = el('speakerSim').checked;
  const events = await playThrough(buffer, { speakerSim });
  const s = summarise(events, expected);
  const counts = {};
  for (const e of events) counts[e.chord] = (counts[e.chord] || 0) + 1;
  const heard = Object.keys(counts).sort((a, b) => counts[b] - counts[a])[0] || '—';
  const row = { expected: expected ? expected.replace('_', ' ') : '', heard: heard.replace('_', ' '), ...s };
  renderResults(`${label}${speakerSim ? ' (speaker simulation)' : ' (direct)'}: ${s.windows} windows, ` +
    `${(s.agreement * 100).toFixed(0)}% agreed, mean confidence ${s.meanConf.toFixed(2)}`, [row]);
  log(`${label}: ${s.windows} windows, heard ${heard}`);
  return row;
}

async function decodeUrl(url) {
  await ensureGraph();
  const res = await fetch(url);
  const bytes = await res.arrayBuffer();
  return state.ctx.decodeAudioData(bytes);
}

// ─── wiring ─────────────────────────────────────────────────────────────────
el('mic').addEventListener('click', async () => {
  try {
    if (state.micStream) await stopMic(); else await startMic();
  } catch (err) {
    log(`microphone failed: ${err.name}: ${err.message}`);
    el('micSettings').textContent = `microphone unavailable (${err.name}). Use a file or the reference chords.`;
  }
});

el('file').addEventListener('click', () => el('wav').click());
el('wav').addEventListener('change', async (event) => {
  const file = event.target.files && event.target.files[0];
  if (!file) return;
  el('fileStatus').textContent = `loaded ${file.name}`;
  try {
    await ensureGraph();
    const buffer = await state.ctx.decodeAudioData(await file.arrayBuffer());
    el('fileStatus').textContent = `${file.name}: ${buffer.duration.toFixed(1)} s, ${buffer.numberOfChannels} channel(s)`;
    await runBufferTest(buffer, file.name);
  } catch (err) {
    el('fileStatus').textContent = `could not decode ${file.name}: ${err.message}`;
    log(`file failed: ${err.message}`);
  }
});

el('clip').addEventListener('click', async () => {
  try {
    const buffer = await decodeUrl('./test-clip-emajor.wav');
    if (!expectedSelect.value) expectedSelect.value = 'E_Major';
    el('fileStatus').textContent = 'bundled clip: 10 s of a strummed E major (GuitarSet, CC BY 4.0)';
    await runBufferTest(buffer, 'bundled E major clip');
  } catch (err) {
    log(`clip failed: ${err.message}`);
  }
});

el('ref').addEventListener('click', async () => {
  el('ref').disabled = true;
  try { await runReferenceTest(); } finally { el('ref').disabled = false; }
});

el('speech').addEventListener('click', () => {
  state.speechActive = !state.speechActive;
  el('speech').setAttribute('aria-pressed', String(state.speechActive));
  if (state.node) state.node.port.postMessage({ type: 'set_speech_active', active: state.speechActive });
  log(`speech window ${state.speechActive ? 'open (detector muted)' : 'closed'}`);
  if (state.speechActive) el('meta').textContent = 'Speech window open: the detector is muted, exactly as in the app';
});

// Hook for automated verification from a browser console or test harness.
window.ZeplinDemo = {
  state,
  ensureGraph,
  runReferenceTest,
  runBufferTest,
  decodeUrl,
  playThrough,
  makeChordBuffer,
  summarise,
  setSpeech: (active) => {
    state.speechActive = active;
    if (state.node) state.node.port.postMessage({ type: 'set_speech_active', active });
  },
};
