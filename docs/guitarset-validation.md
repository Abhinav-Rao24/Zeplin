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

## 6. Learned Per-Chord String Baseline Evaluation (PROMPT 8)

- **B-string quietest frames within the 8 open chords:** 4832
- **B-string wrongly flagged muted by learned p5 baseline:** 698 (**14.45%** false-positive rate, vs. **25.54%** with old rule)
- **Genuinely omitted/muted sounding strings in the 8 chords:** 40946 frames
- **Genuinely omitted/muted strings caught below p5 baseline:** 8969 (**21.90%** true-positive rate)

### Per-Chord Sounding String p5 / p50 Relative Energy Baseline

| Chord | low E (p5/p50) | A (p5/p50) | D (p5/p50) | G (p5/p50) | B (p5/p50) | high e (p5/p50) |
|---|---|---|---|---|---|---|
| `C_Major` | — | 0.0403 / 0.2246 (n=3281) | 0.0252 / 0.2791 (n=4430) | 0.0310 / 0.2548 (n=5141) | 0.0068 / 0.1059 (n=4611) | 0.0036 / 0.0840 (n=2686) |
| `G_Major` | 0.0174 / 0.1479 (n=4774) | 0.0344 / 0.2334 (n=2836) | 0.0349 / 0.1750 (n=5751) | 0.0157 / 0.1695 (n=5941) | 0.0075 / 0.1246 (n=5034) | 0.0067 / 0.1056 (n=2131) |
| `D_Major` | — | — | 0.0365 / 0.4034 (n=4123) | 0.0267 / 0.2182 (n=4301) | 0.0094 / 0.1340 (n=4285) | 0.0074 / 0.1244 (n=1987) |
| `E_Minor` | 0.0038 / 0.0700 (n=1976) | 0.0203 / 0.1881 (n=2033) | 0.0336 / 0.2450 (n=2372) | 0.0230 / 0.1872 (n=2525) | 0.0087 / 0.1266 (n=2215) | 0.0043 / 0.0956 (n=1011) |
| `A_Minor` | — | 0.0892 / 0.4277 (n=1032) | 0.0339 / 0.1256 (n=1503) | 0.0258 / 0.2323 (n=1541) | 0.0131 / 0.1369 (n=1409) | 0.0065 / 0.0650 (n=720) |
| `E_Major` | 0.0080 / 0.0702 (n=6421) | 0.0304 / 0.1660 (n=6639) | 0.0557 / 0.2315 (n=7117) | 0.0247 / 0.2048 (n=6502) | 0.0167 / 0.1590 (n=5684) | 0.0078 / 0.1050 (n=4197) |
| `A_Major` | — | 0.0501 / 0.3408 (n=3497) | 0.0346 / 0.1721 (n=5109) | 0.0141 / 0.1499 (n=5052) | 0.0075 / 0.0641 (n=3755) | 0.0040 / 0.0954 (n=2467) |
| `D_Minor` | — | — | 0.0388 / 0.4769 (n=2479) | 0.0199 / 0.1545 (n=2478) | 0.0074 / 0.1215 (n=2512) | 0.0064 / 0.1267 (n=1281) |

## 7. Per-String Harmonic Decay Feature (150–300 ms vs. 20–150 ms After Onset)

- **Ringing notes** (`dur >= 400ms` & `hex_decay >= 0.25`, N=9750): mono decay ratio p10=`0.2869`, p25=`0.4390`, p50=`0.6196`, p75=`0.7969`, p90=`1.1266`
- **Fast-decaying / dead notes** (`dur <= 180ms` or `hex_decay < 0.10`, N=17810): mono decay ratio p10=`0.0185`, p25=`0.0756`, p50=`0.3699`, p75=`1.0888`, p90=`2.7102`
- **ROC AUC (ringing vs. dead/short on mono mic):** `0.6079`
