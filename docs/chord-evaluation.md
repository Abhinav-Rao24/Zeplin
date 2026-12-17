# GuitarSet evaluation — status

**This is a work in progress, not a result.** Numbers below are a first pass from
the protocol in `docs/chord-recognition.md`, kept here so the next run does not
repeat the work and so the mistakes stay visible.

## What is built

- `tools/guitarset/extract.py` — caches features per excerpt, mirroring the
  browser worklet exactly: 2048-sample Hann FFT at 48 kHz, hop 512, chroma folded
  from 70–1400 Hz with energy accumulation, a 0.6× band-mean noise floor and L2
  normalisation, plus the three gate inputs (RMS dBFS, spectral centroid,
  harmonic ratio). 360 excerpts, 3 h, extracted in 24 s on one core.
- `tools/guitarset/evaluate.py` — leave-one-player-out over all six players,
  performed annotations, a numpy multinomial logistic regression over a 9-frame
  chroma context, the shipped template matcher re-run on identical frames, and
  `mir_eval` WCSR with root / majmin / mirex, per-quality recall and a confusion
  matrix.

## Two protocol errors found and fixed on the way

1. **Wrong vocabulary.** GuitarSet is jazz and pop standards in flat keys with
   sevenths, sus and sixth chords. Mapping it to Zeplin's eight open chords left
   ~95% of frames out of vocabulary and every metric scored 1.0 because
   everything was `N` on both sides. Fixed by evaluating the standard maj/min
   vocabulary (12 roots × {maj, min} + N), where only ~10% of annotated frames
   are `N`. The eight open chords will be reported as a separate subset.
2. **Solo excerpts.** Half of GuitarSet is solo single-note playing, annotated
   with the underlying chord anyway. Scoring a chord recogniser on melodies it
   cannot possibly label measures the corpus, not the system. `--comping-only`
   restricts evaluation to the 180 strummed accompaniment excerpts.

## First pass (not to be quoted)

180 comping excerpts, leave-one-player-out, 12 epochs, train stride 3:

| System | root (mean / median) | majmin (mean / median) | mirex (mean / median) |
| --- | --- | --- | --- |
| trained classifier | 0.349 / 0.331 | 0.294 / 0.251 | 0.294 / 0.251 |
| template matcher | 0.076 / 0.056 | 0.063 / 0.040 | 0.063 / 0.040 |

## Why these numbers are not yet trustworthy

- **The baseline is implausibly low.** A chroma template matcher on real guitar
  audio should sit near the published 0.541 root, not 0.076. Something in the
  harness is wrong: the most likely candidates are (a) reference/audio time
  alignment, (b) scoring silent frames as wrong where the annotation still names
  a chord, (c) the chroma fold or the template normalisation diverging from the
  worklet's. Until the baseline reproduces something in the published range, no
  delta between it and the model means anything.
- **The model is underfit by construction**: one hidden linear layer, 12 epochs,
  every third frame. It needs the numbers from a converged run before it is
  compared to anything.
- **No confidence intervals yet.** The bootstrap over songs is implemented in the
  protocol but not yet reported.

## Next

1. Fix the baseline until it lands in the published range, then freeze it.
2. Train to convergence with several seeds, report the delta with song-level
   bootstrap CIs.
3. Only then decide whether a learned model replaces the templates in the
   worklet, and write the result up in this file.
