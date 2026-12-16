# Deep pass: what the evidence says, and what changed because of it

This is the research pass behind the `instinct/deep-pass` branch. Each section
states the finding, the source, and the change it produced.

## 1. Template matching has a known ceiling, and that is fine here

Zeplin matches a 12-bin chroma against eight binary templates. Published
numbers put a binary-template baseline well below neural recognisers on real
guitar audio:

- On GuitarSet, held out by player, a binary-template baseline scores 0.541
  root accuracy against 0.729 for a small CRNN trained on the same data
  (alberto-chord-crnn model card, evaluated with `mir_eval`).
  <https://huggingface.co/shawon/alberto-chord-crnn>
- Across the whole accessible field on GuitarSet, root accuracy clusters at
  77–82% (BTC 80.9, HCQT variant 80.5); nobody is far ahead.
  <https://selektaudio.com/chord-recognition>

What that means for Zeplin: on eight open chords with a clean single
instrument and a close microphone, templates are the right trade — they need no
training data, no model download, and no per-frame inference budget, and the
eight classes are maximally separated in chroma space. The cost is real
confusion between chords that share two of three notes (C/Am, G/Em), which is
exactly what the ambiguity gate in `coach/policy.go` is for: near-ties are not
reported as mistakes.

Rejected for phase 1: shipping a neural recogniser in the browser. The honest
comparison (Basic Pitch at ~1–2 s per answer versus a template pass at ~0.2 s,
from the Sonora browser implementation) is the wrong trade for a loop that has
to answer inside a strum. <https://github.com/TheVangoog/Sonora>

## 2. The latency budget is 100 ms for the interaction, not for the answer

Nielsen's three response-time limits: 0.1 s is where an interface feels like it
is reacting to you directly; 1.0 s keeps the flow of thought intact.
<https://www.nngroup.com/articles/response-times-3-important-limits/>

Zeplin's split: the detector fires ~40 ms after the strum onset (the worklet's
guard window), the server decision measures at ~1.2 ms on this machine
(`GET /api/metrics`), and the coaching sentence arrives after that. So the
on-screen reaction can be inside 100 ms while the *spoken* line lands later,
which is the right order: the visual check is immediate, the coaching is not
competing with the student's own ears for the first few hundred milliseconds.

This is why the screen is the primary channel and the voice is secondary. It is
also why the engine reports both numbers separately: server decision time is a
fact, end-to-end includes audio capture and paint and is measured in the
browser.

## 3. Coach the fix, not the diagnosis

The user's own stated priority (2026-11-17) was to correct the mistake rather
than identify it. The evidence agrees:

- Feedback without a recommendation is the damaging case; delaying it lets the
  student form their own judgement first. *Quality Practice*, MuHo Detmold.
- Reduced-frequency feedback retains better than continuous correction:
  Winstein & Schmidt (1990), <https://doi.org/10.1037/0278-7393.16.4.677>;
  guidance hypothesis in Salmoni, Schmidt & Walter (1984),
  <https://doi.org/10.1037/0033-2909.95.3.355>.
- Sound-directed (external focus) instruction beats body-directed instruction
  for musicians: Mornell & Wulf (2019),
  <https://journals.sagepub.com/doi/10.1177/0022429418801573>.

Changes: the whole coaching path moved out of the orchestrator's if/else ladder
into `coach/policy.go`, with spacing, an ambiguity gate, escalation and
sound-focused wording; cues are derived from the finger delta between the two
shapes. See `docs/coach-policy.md` for the rule list and its tests.

## 4. What a genuinely better approach looks like than the obvious one

The obvious build is: detect the chord, compare with the target, say "wrong,
that was G". Three things here are deliberately not that:

1. **Refuse to assert.** A low-confidence or near-tied match produces no
   verdict at all. The screen still shows what was heard, so nothing is hidden;
   the tutor simply does not claim something it cannot support.
2. **Derive the correction.** `DiffShapes` turns the gap between the played
   shape and the target shape into one named finger move, so the line is
   actionable even for a student who does not know what "G major" looks like
   yet.
3. **Show the evidence.** The worklet now ships the 12-bin chroma, and the UI
   draws it. A student can see a missing third or a stray open string without
   being told what to do about it, which is the intrinsic-feedback channel the
   motor-learning literature says should carry most of the load.

## 5. What is still unvalidated

- Chord-detection accuracy on real microphone audio. There is no guitar in this
  environment, so this branch changes the *transport and the policy*, not the
  detector's thresholds. The existing GuitarSet harness (`cmd/guitarset-validate`)
  remains the way to measure it, and the dev audio-file mode
  (`NEXT_PUBLIC_DEV_AUDIO_FILE=true`) plays a recording through the real
  worklet for a manual check.
- Whether the cue wording actually helps a beginner. The library is data and is
  served at `GET /api/coach/cues` for review.
- Per-string diagnosis stays off and out of phase 1, as previously decided.
