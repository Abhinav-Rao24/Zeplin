# Chord recognition: what the literature says, and what this build can honestly do

This is the research pass behind replacing Zeplin's chroma-template matcher with
a learned model. It states what is known, what the numbers actually are, what
fails, and — given the machine this repo is being developed on — what kind of
model can be trained here and evaluated honestly.

## 1. The task and the metric

Automatic chord recognition (ACR) labels frames of audio with a chord symbol
from a fixed vocabulary. The standard metric is **weighted chord symbol recall
(WCSR)**: the fraction of annotated duration labelled correctly. `mir_eval` is
the reference implementation and provides the comparison operators that decide
what "correct" means: `root`, `majmin` (triad quality collapsed to major/minor),
`triads`, `sevenths`, and strict full-symbol equality.
(Lardet 2026, §3.2 — <https://arxiv.org/abs/2512.22621>; mir_eval —
<https://github.com/craffel/mir_eval>)

Two consequences that matter for reporting:

- A root-only score flatters a system. Root accuracy of 80% with 64% sevenths is
  a different system from 80% root with 78% sevenths.
- The mean over songs and the median differ by roughly 2 points; papers that
  report one are not comparable to papers that report the other. Lardet measured
  the median about 2% above the mean on the same predictions.

So any number this repo publishes must say which operator, mean or median, and
which split.

## 2. What the published numbers are

| System | Data | Reported | Source |
| --- | --- | --- | --- |
| Binary chroma template baseline | GuitarSet, held out by player | root 0.541, majmin 0.516 | alberto-chord-crnn model card, `mir_eval` <https://huggingface.co/shawon/alberto-chord-crnn> |
| Small CRNN, same data and split | GuitarSet, player 05 held out | root 0.729, majmin 0.689 | same |
| BTC (bi-directional transformer) | McGill Billboard + Isophonics + RWC-Pop + USPop, 5-fold | WCSR majmin 82.7 ± 1.0, root 82.7 ± 1.2 | Park et al., ISMIR 2019 <https://archives.ismir.net/ismir2019/paper/000075.pdf> |
| BTC, evaluated on GuitarSet | GuitarSet | root 80.9, sevenths 64.6 | btc-hcqt benchmark <https://github.com/marcusfkelley/btc-hcqt> |
| BTC + harmonic CQT front end | GuitarSet | root 80.5, sevenths 63.0 (a tie, inside CIs) | same |
| The accessible field on GuitarSet | GuitarSet | root clusters at 77–82% (BTC, CREMA, Chordino and variants) | <https://selektaudio.com/chord-recognition> |

The honest reading of that table:

- **The template matcher Zeplin ships today is at the level of a binary-chroma
  baseline**: root accuracy in the mid-50s on real guitar audio, against ~73%
  for a small CRNN trained on the same data and split. That is the gap worth
  closing, and it is ~18 points, not 2.
- **Everything good is far above "no training".** BTC needs a transformer and a
  large corpus; MIREX 2025 systems pre-train on 41 h + 62 h of audio and
  fine-tune on ~16 h (Wu et al., MIREX 2025 system description,
  <https://futuremirex.com/portal/wp-content/uploads/2025/audio-chord-estimation/wu-ensemble.pdf>).
- **Front end matters less than people hope.** A reassignment-based chroma with
  synthetic templates was reported comparable to a DNN-learned chroma extractor
  (ICASSP 2019, <https://doi.org/10.1109/icassp.2019.8682774>), and an HCQT front
  end on top of BTC moved nothing outside the confidence interval. So the win
  here is the *model*, not a fancier transform.

## 3. What actually fails

- **Rare qualities.** Classifiers do badly on rare chords; a large vocabulary is
  imbalanced toward major. The F:sus2 / F:maj confusion is the canonical example
  (Lardet 2026, §4). For Zeplin's eight open chords this is the good case: all
  eight are frequent, and the vocabulary is 8, not 170.
- **Chords that share two of three notes.** C/Am, G/Em differ by one pitch class.
  In chroma space they are close, which is exactly why the current build has an
  ambiguity gate instead of asserting a wrong chord.
- **Inversions and bass.** Root-position assumptions break when the lowest
  sounding note is not the root; the current worklet handles this with a separate
  YIN bass estimate rather than the chord head.
- **Tuning drift.** A guitar a few cents flat smears every partial across two
  chroma bins. The worklet compensates with a measured tuning offset before
  folding; any learned model must get the same treatment or it will learn the
  drift as a chord difference.
- **Percussive strum noise.** Pick attack and body thump are broadband and
  inharmonic; they dominate frames that are not steady-state chord. The existing
  three gates (RMS, spectral centroid, harmonic ratio) exist for this reason.

## 4. GuitarSet, and the split that must be used

GuitarSet is 360 excerpts (3 h) from six players on one acoustic guitar, recorded
with a hexaphonic pickup plus a mono microphone, with time-aligned string/fret
annotations, beats, and both *instructed* and *performed* chord annotations (Xi
et al., ISMIR 2018, <https://guitarset.weebly.com/uploads/1/2/1/6/121620128/xi_ismir_2018.pdf>;
data: <https://zenodo.org/records/3371780>, CC BY 4.0).

Two things to get right or the numbers are worthless:

- **Split by player, not by file.** The published CRNN comparison holds player 05
  out and trains on 00–04. Random file splits leak the player and inflate scores.
- **Use performed, not instructed, annotations.** The performed chords are
  inferred from the notes actually played; the instructed ones are the lead sheet
  the player was given, and they differ.

## 5. The hardware reality for this build

This development box is **1 vCPU, 1 GB RAM, no GPU, 494 GB disk**. That rules out
what the literature does:

- A BTC-sized transformer, or a CRNN trained for 30 epochs, is not trainable
  here at any reasonable time, and PyTorch itself (≈800 MB of wheels, plus
  activations) is a memory risk at 1 GB.
- Decoding 3 h of audio and computing a CQT for every excerpt on one core is
  hours of wall clock, so the front end has to be cached once and reused.

So the plan is the strongest thing that is actually trainable and evaluable
here, not a claim of state of the art. It was reviewed against the usual
reviewer objections (via the DeepSeek API, 6.7k tokens) and the protocol below
incorporates that review:

1. **Front end identical to the worklet's**: FFT → log-frequency band energies →
   folded to 12 chroma bins with the measured tuning offset, plus a short
   temporal context (≈9 frames). This keeps the deployed detector and the trained
   one on the same features, so the evaluation is about the model, not the input.
2. **Model**: a small discriminative classifier trained on cached frames — a
   multinomial logistic regression and a one-hidden-layer MLP over the context
   window, in NumPy. Learned weights, not templates. Explicitly *not* a CRNN, and
   the doc will say so.
3. **Evaluation protocol**, fixed before any training run:
   - **Leave-one-player-out, six folds**, on cached features. One held-out player
     is a single number; six folds give a mean ± sd and test player
     generalisation. All selection (any hyper-parameter, threshold or early
     stop) happens inside the training folds, never on the held-out player.
   - **Baseline re-run on identical inputs.** The template matcher is executed on
     the same frames, same channel, same vocabulary, same gates and same
     post-processing as the model. The published 0.541 from a model card is cited
     as context only, never as the delta.
   - **Scoring**: `mir_eval` WCSR with root, majmin and strict operators, mean and
     median both reported, scored over the full timeline. No-chord frames are
     reported both included and excluded, never silently dropped.
   - **Vocabulary**: GuitarSet's performed chords mapped to the eight open chords
     plus `other`; coverage reported, enharmonics normalised.
   - **Beyond the headline**: per-quality recall, a confusion matrix, macro
     accuracy, several seeds for the MLP, and song-level bootstrap confidence
     intervals on the delta.
4. **What the claim is allowed to be**: a learned small discriminative frame
   classifier over the same chroma features, with a 9-frame context window as its
   only temporal modelling. That supports "learned weights beat hand-set
   templates on the same features". It does not support "competitive with
   CRNN/BTC", and the CRNN result (root 0.729, same data and split) is printed
   next to it as the ceiling this does not reach.
4. **Reported honestly**: training time, machine, and the ceiling that the model
   class imposes, with the CRNN result (root 0.729) named as the number this does
   not reach.

If that delta is small, that is the finding, and the recommendation changes to
"ship the model only if it beats the baseline by more than the run-to-run noise",
which is exactly what a research-grade evaluation is for.
