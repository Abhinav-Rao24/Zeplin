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

3. **Vocabulary built from a dict with enharmonics.** `PITCH_CLASS` holds both
   spellings (`Db` and `C#`), so the label list came out 35 names long against 24
   templates: the baseline was labelling its predictions with the wrong names and
   scored 0.076 instead of 0.191. Canonical roots only now.

## Current numbers (still not final)

180 comping excerpts, leave-one-player-out, 12 epochs, train stride 3, worklet
chroma:

| System | root (mean / median) | majmin (mean / median) | mirex (mean / median) |
| --- | --- | --- | --- |
| trained classifier | 0.349 / 0.331 | 0.293 / 0.251 | 0.293 / 0.251 |
| template matcher | 0.191 / 0.143 | 0.133 / 0.084 | 0.133 / 0.084 |

Same run with a conventional log-compressed chroma (65–2000 Hz, no noise floor),
which exists only to show how much is front end versus model: baseline 0.104,
model 0.352 — the model is insensitive to the front end, the template matcher is
not.

## Why these numbers are not yet trustworthy

- **The baseline is still below the published 0.541 root** (0.191 here). Three
  explanations are left and they need separating: no temporal smoothing (the
  matcher decides frame by frame, published baselines smooth over chords), silent
  frames scored as wrong where the annotation still names a chord, and the
  worklet's deliberately crude chroma. The log-chroma run suggests the third is
  not the main one.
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

## The front end is the limiter, not the matcher (Dec 19)

Smoothing was the first suspect and it is not the cause. Adding a majority-vote
window and minimum-duration absorption to the frame-wise baseline, sweeping five
settings on the same 180 comping excerpts:

| smoothing | root | 95% CI |
| --- | --- | --- |
| none (as before) | 0.191 | 0.165–0.220 |
| 15 frames (~160 ms) | 0.197 | 0.169–0.228 |
| 15 frames + 300 ms min duration | 0.190 | 0.161–0.224 |
| 25 frames + 300 ms | 0.190 | 0.160–0.224 |
| 9 frames + 250 ms | 0.191 | 0.161–0.225 |

The second suspect was the front end, and that one holds. Running the *same* 24
templates, the *same* excerpts and the *same* mir_eval scoring, with only the
chroma swapped for a real constant-Q transform (`tools/guitarset/cqt_baseline.py`,
librosa `chroma_cqt`, C2 up, 512 hop, dev-only dependency):

| front end | root | majmin |
| --- | --- | --- |
| worklet chroma, frame-wise | 0.191 | 0.133 |
| worklet chroma, smoothed | 0.197 | 0.142 |
| CQT chroma, frame-wise | 0.485 | 0.358 |
| CQT chroma, smoothed | 0.576 | 0.449 |

0.576 root lands in the published range (0.541 for a binary-template baseline on
GuitarSet, alberto-chord-crnn model card). So the protocol, the vocabulary and
the template matcher are all sound, and the shipped detector's accuracy ceiling
is its chroma.

The mechanism is arithmetic. The worklet runs a 2048-point FFT at 48 kHz, so a
bin is 23.4 Hz wide. Between 82 Hz (low E) and 330 Hz (high E) adjacent semitones
are 5 to 19 Hz apart: less than one bin. The low half of the guitar collapses
into a few bins, which is where chord identity is decided, while a CQT holds 12
bins per octave at every pitch. That is also why the log-chroma control changed
so little: both variants shared the same resolution limit.

Consequence for the build: replacing the chroma with a constant-Q front end is
worth far more than any model. It costs no weights and no network, and the same
templates then score in the published range. That work starts next, validated
offline with this harness before it goes in the worklet.

Also landed: `evaluate.py` now reports song-level bootstrap 95% CIs and, with
`--seeds`, the spread across independent initialisations, so the next
model-vs-baseline comparison is reported with uncertainty rather than a bare mean.

## Converged run, with uncertainty (Dec 19)

Same protocol, every choice fixed inside the training folds, 40 SGD passes over
every second frame, two independent initialisations per fold, span smoothing
(15-frame majority vote, 300 ms minimum duration) applied identically to both
systems. 180 comping excerpts, held out by player, song-level bootstrap.

| system | root (mean, 95% CI) | majmin (mean, 95% CI) | median root |
| --- | --- | --- | --- |
| template matcher | 0.190 (0.161–0.224) | 0.140 (0.116–0.168) | 0.126 |
| trained classifier | 0.417 (0.381–0.454) | 0.351 (0.316–0.387) | 0.430 |

Delta: root +0.227, majmin +0.211. The intervals do not overlap, so the model
beats the templates on this front end. Seed-to-seed spread is 0.010 root and
0.009 majmin, well inside the bootstrap interval: the remaining uncertainty is
which songs are hard, not where training landed.

Two things this does not say. It does not say the model is better than a CQT
template matcher, because the model was trained on the worklet chroma and the
CQT baseline was not re-trained. And it does not say the model should ship: at
0.417 root on jazz and pop standards, with an eight-chord teaching vocabulary,
the practical question is whether a CQT front end gets the templates to the same
place for no weights and no download. That comparison is next.

## A chroma the browser can afford (Dec 19)

The obvious fix is a constant-Q transform. The worklet cannot run librosa, so the
question is what a real-time AudioWorklet can afford. Prototype:
`tools/guitarset/multires_chroma.py`. One analysis per frame per octave, with the
window length chosen so every semitone gets at least two FFT bins:

| octave | range | FFT |
| --- | --- | --- |
| C2–B2 | 65–131 Hz | 16384 |
| C3–B3 | 131–262 Hz | 8192 |
| C4–B4 | 262–523 Hz | 4096 |
| C5–B5 | 523–1046 Hz | 2048 |

Semitone bands are half-tone wide, summed in energy, folded to twelve pitch
classes, then the same templates and the same smoothing as every other row here.

| front end | root | majmin |
| --- | --- | --- |
| worklet 2048-point FFT | 0.190 | 0.140 |
| librosa CQT (reference) | 0.576 | 0.449 |
| multi-resolution, browser-feasible | 0.517 | 0.456 |

Two halves of the corpus behave very differently (0.602 root on the first 90
excerpts, 0.431 on the second 90), which is why player-held-out folds and
song-level intervals are the only honest way to report this.

So the shipped matcher, with no model, no weights and no download, can reach the
published range if the front end is fixed. That is the work to do next: port this
prototype into the AudioWorklet, keep the event contract at v3, and prove with
the existing Node harness that detection still fires on real guitar and that
10 seconds of speech still produces zero events.
