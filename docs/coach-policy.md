# The coaching policy

`coach/policy.go` decides whether Zeplin says anything about a strum, and what
it says. The lesson logic in `lessons/` owns progress, timing and the mistake
log; the policy owns the sentence.

## Why a policy at all

A tutor that comments on every strum is worse than one that stays quiet. The
motor-learning literature on augmented feedback is consistent on this:

- **Guidance hypothesis.** Feedback that is present improves performance while
  it is being given and can degrade what is retained. Salmoni, Schmidt & Walter
  (1984), *Knowledge of results and motor learning: a review and critical
  reappraisal*, Psychological Bulletin 95(3), 355–386.
  <https://doi.org/10.1037/0033-2909.95.3.355>
- **Reduced relative frequency.** Practising with feedback on a smaller share of
  trials was as good or better for retention than feedback on every trial.
  Winstein & Schmidt (1990), *Reduced frequency of knowledge of results enhances
  motor skill learning*, JEP:LMC 16(4), 677–691.
  <https://doi.org/10.1037/0278-7393.16.4.677>
- **Delay beats interruption.** Practice guidance for musicians recommends
  letting a student form their own judgement before correcting them. *Quality
  Practice*, Hochschule für Musik Detmold (MuHo manual), section on feedback.
  <https://www.hfm-detmold.de/fileadmin/lia_hfm_2014/pool/Netzwerk_MuHo_Williams_UEben_manual_EN.pdf>
- **External focus.** Instructions aimed at the sound being produced help
  musicians more than instructions aimed at finger mechanics. Mornell & Wulf
  (2019), *Adopting an external focus of attention enhances musical
  performance*, Journal of Research in Music Education.
  <https://journals.sagepub.com/doi/10.1177/0022429418801573>

That is why most cues describe the sound ("let it ring as loud as its
neighbours") rather than the body ("arch your finger"), and why silence is the
default on a clean strum.

## The rules, in the order they apply

1. **Clean strum → silence.** A clean strum produces no line. The screen
   confirms it; the tutor does not.
2. **Bandwidth.** If the chord match scores below 0.62, the strum is not
   asserted to be the wrong chord. A weak match is not evidence.
3. **Ambiguity.** If the target is the runner-up template and within 0.06 of the
   winner, the strum is treated as close, not wrong.
4. **Spacing.** At least 2 strums pass between spoken corrections. The first
   mistake of a session is always allowed to speak.
5. **Quiet after clean.** Once 3 clean strums have happened since the last cue,
   coaching stops until something new goes wrong.
6. **Escalation.** Repeats of the same error walk a fixed ladder, one stage per
   attempt: name the target → name the single finger move → slow it right down
   → play the reference and copy it. The ladder never repeats a stage verbatim.

## Where the finger move comes from

`coach.DiffShapes` compares the shape the student landed on with the shape they
were aiming for and returns the strings whose fret differs. When exactly one
string moves, the stage-1 cue names that finger, string and fret. This is why
the tutor can say *"Move your ring finger to the A string, fret 3"* instead of
*"that was G major"*: the correction is derived from the two shapes, not
written per chord pair.

## What is tested, and what is not

`coach/policy_test.go` covers each rule: bandwidth, ambiguity, spacing, quiet
after clean, escalation order, that no cue is longer than 16 words or contains
markup, and that no wrong-chord cue contains scolding language.

Not tested: whether the cue *text* helps a real beginner. That needs a player.
The cue library is exposed at `GET /api/coach/cues` so it can be read and
rewritten without touching code.
