# Per-String Muted & Buzz Diagnostics (Experimental)

`PerStringDiagnostics` is **disabled by default** (`PER_STRING_DIAGNOSTICS=false`).

## What the Detector Assumes

1. **Standard A=440 Hz tuning (compensated by calibrated offset):**
   The worklet computes each active string's expected fundamental as:
   `f0 = open_freq[s] * 2^(fret / 12) * 2^(tuning_offset_cents / 1200)`
   using the fingering table in `lessons/chord_library.go`.
2. **FFT resolution at 48 kHz / 2048 samples (~23.4 Hz/bin):**
   Low-string fundamentals (E2 = 82.4 Hz, A2 = 110.0 Hz) sit only ~3.5–4.7 bins apart, so `±6%` / `±1 bin` fundamental bands overlap slightly on adjacent low strings.
3. **Normalized spectral energy & harmonic series:**
   - **Muted:** Fundamental band energy is `< 12%` of the strongest active string and `< 0.015` of total energy (`70–4000 Hz`).
   - **Buzzing:** Harmonic-to-broadband energy ratio (`h=1..4` vs `0.85*f0..4.5*f0`) is `< 0.25` while broadband energy is `>= 0.08`.

## Validation Status

**Unvalidated on a real guitar.** All current thresholds and fixtures (`lessons/testdata/{clean,muted,buzzing}_strums.json`) are synthetic. Do not treat per-string flags as ground truth until calibrated against real acoustic and electric recordings.

## What Is Needed to Validate It

1. **Real-instrument dataset:** Record 20+ strums per open chord across at least 2–3 guitars (steel-string acoustic, nylon, electric) at realistic mic distances (1–3 ft) with labeled clean, single-muted, and fret-buzzing examples.
2. **Precision/recall sweep:** Run the recorded PCM through the AudioWorklet and `diagnoseStrings`, tuning `MutedRelativeEnergyRatio`, `MutedAbsEnergyThreshold`, `BuzzHarmonicRatioThreshold`, and `BuzzBroadbandThreshold` to keep false positives near zero.
3. **Bass-string bin resolution check:** Verify whether `FFT_SIZE = 4096` (~11.7 Hz/bin) is needed to cleanly separate E2/A2/D3 fundamentals without hurting latency.
