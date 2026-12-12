# GuitarSet Band Math Validation

Measured across **180 comping excerpts** from Zenodo record `3371780` (`audio_mono-mic.zip`, `audio_hex-pickup_debleeded.zip`, `annotation.zip`), resampled from 44.1 kHz to 48 kHz and processed with the exact `FFT_SIZE = 2048` Hann-windowed spectrum and `computePerStringMetrics` math from `frontend/public/worklet/guitar-dsp-processor.js`.

- **Transducer alignment:** Cross-correlation lag median = `312` samples (`6.50 ms` at 48 kHz).

## 1. Per-String Correlation (Aligned Mono Band Energy vs. Hex Channel)

| String | Samples | Pearson r |
|---|---|---|
| low E | 82456 | 0.4988 |
| A | 123530 | 0.5367 |
| D | 144336 | 0.3818 |
| G | 134421 | 0.3619 |
| B | 117871 | 0.4490 |
| high e | 53146 | 0.4824 |

## 2. Single-String Rank-1 Accuracy

On annotation frames where exactly one string sounded:

| String | Frames | Ranked #1 | Accuracy |
|---|---|---|---|
| low E | 8293 | 4191 | 50.54% |
| A | 7355 | 5423 | 73.73% |
| D | 3616 | 2638 | 72.95% |
| G | 1154 | 767 | 66.46% |
| B | 1217 | 560 | 46.01% |
| high e | 381 | 209 | 54.86% |
| **Overall** | **22016** | **13788** | **62.63%** |

## 3. Clean Single-String Fundamental Band Energy Percentiles

| String | N | p5 | p10 | p25 | p50 (median) | p75 | p90 | p95 |
|---|---|---|---|---|---|---|---|---|
| low E | 8293 | 0.0448 | 0.0790 | 0.2085 | 0.5349 | 0.7904 | 0.9174 | 0.9557 |
| A | 7355 | 0.1994 | 0.2896 | 0.4606 | 0.6623 | 0.8136 | 0.9096 | 0.9431 |
| D | 3616 | 0.1068 | 0.1708 | 0.3757 | 0.6915 | 0.9189 | 0.9677 | 0.9806 |
| G | 1154 | 0.0260 | 0.0653 | 0.1962 | 0.4418 | 0.7316 | 0.8905 | 0.9326 |
| B | 1217 | 0.0127 | 0.0287 | 0.0968 | 0.2543 | 0.5377 | 0.7861 | 0.8859 |
| high e | 381 | 0.0141 | 0.0312 | 0.1187 | 0.3360 | 0.7181 | 0.8955 | 0.9310 |

## 4. The B-String Test (Multi-String Strums Where B Is Quietest Real String)

- **Multi-string strum frames with B quietest active string:** 16791
- **Wrongly flagged muted by current thresholds:** 4288 (**25.54%** false-positive rate)
- **B-string absolute band energy (p5 / p50):** `0.0025` / `0.0409`
- **B-string relative energy vs. loudest string (p5 / p50):** `0.0040` / `0.0849`

## 5. Current vs. Proposed Threshold Table (Not Applied Yet)

| Threshold Constant | Current (Hand-Picked) | Proposed (GuitarSet Derived) | Basis |
|---|---|---|---|
| `MinActiveStringEnergy` | `0.0100` | `0.0354` | Median 5th percentile of clean single-string energy |
| `MutedAbsEnergyThreshold` | `0.0150` | `0.0025` | Min(5th pct single-string energy, 5th pct quietest-B strum energy) |
| `MutedRelativeEnergyRatio` | `0.1200` | `0.0040` | 5th percentile of `B_energy / max_active_energy` on clean quiet-B strums |
| `BuzzHarmonicRatioThreshold` | `0.2500` | `0.1790` | Minimum 5th percentile harmonic-to-broadband ratio across clean single strings |
| `BuzzBroadbandThreshold` | `0.0800` | `0.9912` | Median 95th percentile broadband energy across clean single strings |
