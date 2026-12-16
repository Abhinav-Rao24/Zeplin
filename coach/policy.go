// Package coach decides when and how Zeplin speaks about a strum.
//
// The policy is deliberately not "one line per strum". Motor-learning research
// on augmented feedback says frequent correction improves how a learner performs
// right now but degrades what they retain (the guidance hypothesis, Salmoni,
// Schmidt & Walter 1984; Winstein & Schmidt 1990 showed a reduced relative
// frequency of feedback was as good or better for retention). So the policy
// speaks less than it could, and it prefers cues that describe the sound the
// student is aiming for over cues that describe body mechanics, because
// external-focus instructions have been shown to help musicians more than
// internal-focus ones (Mornell & Wulf 2019).
//
// See docs/coach-policy.md for the rules and their sources.
package coach

import (
	"fmt"
	"strings"
)

// Kind is the class of error a strum showed.
type Kind string

const (
	KindNone        Kind = ""
	KindWrongChord  Kind = "wrong_chord"
	KindWrongBass   Kind = "wrong_bass"
	KindMutedString Kind = "muted_string"
	KindBuzz        Kind = "buzz"
	KindUnevenStrum Kind = "uneven_strum"
)

// Cue is one spoken line. Text is a single instruction, never a diagnosis plus
// a lecture: the student is holding a guitar, not reading.
type Cue struct {
	ID    string `json:"id"`
	Kind  Kind   `json:"kind"`
	Stage int    `json:"stage"`
	Text  string `json:"text"`
}

// Observation is everything the policy is allowed to look at for one strum.
type Observation struct {
	Kind     Kind
	Target   string // canonical chord id, e.g. "C_Major"
	Detected string // canonical chord id the worklet matched
	// TargetName and DetectedName are the spoken names ("C major"). When empty
	// the policy falls back to the id with underscores removed.
	TargetName   string
	DetectedName string
	Confidence   float64
	// RunnerUp is the second-best template match and its score. A close second
	// is evidence the strum is ambiguous rather than wrong.
	RunnerUp      string
	RunnerUpScore float64
	// StringIdx is the 0-based string the error is about (0 = low E), or -1.
	StringIdx int
	// BassNote is the detected bass note name, e.g. "A2".
	BassNote string
	// AttemptsThisKind counts consecutive strums carrying the same error kind.
	AttemptsThisKind int
	// StrumsSinceCue counts strums since the last spoken cue.
	StrumsSinceCue int
	// CleanSinceCue counts clean strums since the last spoken cue.
	CleanSinceCue int
}

// Decision is the policy's answer for one strum.
type Decision struct {
	Speak  bool   `json:"speak"`
	Cue    Cue    `json:"cue"`
	Reason string `json:"reason"`
}

// Tuning knobs. Exported so they can be shown in /api/coach/cues and tested.
const (
	// BandwidthConfidence: below this match score the worklet's answer is not
	// trustworthy enough to tell a student they played the wrong chord.
	BandwidthConfidence = 0.62
	// AmbiguityMargin: if the runner-up is within this of the winner, the strum
	// is treated as ambiguous, not as a named wrong chord.
	AmbiguityMargin = 0.06
	// MinStrumsBetweenCues is the reduced-frequency floor: at least this many
	// strums pass between two spoken corrections.
	MinStrumsBetweenCues = 2
	// QuietAfterClean: once this many clean strums have happened since the last
	// cue, stop talking and let the student play.
	QuietAfterClean = 3
)

// ChordShape is the minimum the policy needs to know about a chord shape.
type ChordShape struct {
	Name   string
	Frets  []int // -1 muted, 0 open, N fret
	Finger []int // 0 none, 1 index .. 4 pinky
}

var stringNames = []string{"low E", "A", "D", "G", "B", "high e"}
var fingerNames = []string{"", "index", "middle", "ring", "pinky"}

// StringName returns the spoken name of a string index.
func StringName(idx int) string {
	if idx >= 0 && idx < len(stringNames) {
		return stringNames[idx]
	}
	return "unknown"
}

func display(name string) string {
	return strings.ReplaceAll(name, "_", " ")
}

// FingerDelta describes the smallest set of finger moves that turns one shape
// into another. This is what lets Zeplin coach a specific fix instead of just
// naming the chord the student landed on.
type FingerMove struct {
	StringIdx int    `json:"string_index"`
	String    string `json:"string"`
	Finger    int    `json:"finger"`
	FingerStr string `json:"finger_name"`
	FromFret  int    `json:"from_fret"`
	ToFret    int    `json:"to_fret"`
}

// DiffShapes returns the strings whose fret differs between two shapes.
func DiffShapes(from, to ChordShape) []FingerMove {
	var moves []FingerMove
	n := len(to.Frets)
	for i := 0; i < n; i++ {
		var f int
		if i < len(from.Frets) {
			f = from.Frets[i]
		}
		if f == to.Frets[i] {
			continue
		}
		finger := 0
		if i < len(to.Finger) {
			finger = to.Finger[i]
		}
		moves = append(moves, FingerMove{
			StringIdx: i,
			String:    StringName(i),
			Finger:    finger,
			FingerStr: fingerNames[finger],
			FromFret:  f,
			ToFret:    to.Frets[i],
		})
	}
	return moves
}

// cueChain returns the escalation ladder for an error kind, most actionable
// first. Stage indexes into it; the last stage repeats.
func cueChain(kind Kind, target, detected string, shape *ChordShape, strIdx int, bassNote string, moves []FingerMove, names ...string) []Cue {
	targetName := display(target)
	if len(names) > 1 && names[0] != "" {
		targetName = names[0]
	}
	detectedName := display(detected)
	if len(names) > 1 && names[1] != "" {
		detectedName = names[1]
	}
	switch kind {
	case KindWrongChord:
		chain := []Cue{
			{Kind: kind, Stage: 0, Text: fmt.Sprintf("Try %s again, and let the shape settle before the strum.", targetName)},
		}
		// A single finger move is the actionable version: name the move, not the mistake.
		if len(moves) == 1 {
			m := moves[0]
			chain = append(chain, Cue{Kind: kind, Stage: 1,
				Text: fmt.Sprintf("Move your %s finger to the %s string, fret %d.", m.FingerStr, m.String, m.ToFret)})
		} else if len(moves) > 1 {
			chain = append(chain, Cue{Kind: kind, Stage: 1,
				Text: fmt.Sprintf("Two things move for %s. Set them one at a time.", targetName)})
		} else {
			chain = append(chain, Cue{Kind: kind, Stage: 1,
				Text: fmt.Sprintf("Start from the %s shape and build %s finger by finger.", detectedName, targetName)})
		}
		chain = append(chain, Cue{Kind: kind, Stage: 2,
			Text: fmt.Sprintf("Slow it right down: place each finger for %s, then strum once.", targetName)})
		chain = append(chain, Cue{Kind: kind, Stage: 3,
			Text: fmt.Sprintf("Play the reference %s, then copy what you hear.", targetName)})
		return chain
	case KindWrongBass:
		s := StringName(strIdx)
		return []Cue{
			{Kind: kind, Stage: 0, Text: fmt.Sprintf("%s is ringing under %s. Let that string go quiet.", strings.ToLower(bassNote), targetName)},
			{Kind: kind, Stage: 1, Text: fmt.Sprintf("Rest your thumb on the %s string before you strum %s.", s, targetName)},
			{Kind: kind, Stage: 2, Text: fmt.Sprintf("Strum %s from the %s string down, not from the top.", targetName, s)},
		}
	case KindMutedString:
		s := StringName(strIdx)
		return []Cue{
			{Kind: kind, Stage: 0, Text: fmt.Sprintf("The %s string is dropping out. Let it ring as loud as its neighbours.", s)},
			{Kind: kind, Stage: 1, Text: fmt.Sprintf("Move that fingertip on the %s string closer to the fret.", s)},
			{Kind: kind, Stage: 2, Text: fmt.Sprintf("Pluck the %s string alone, get it ringing, then strum %s again.", s, targetName)},
		}
	case KindBuzz:
		s := StringName(strIdx)
		return []Cue{
			{Kind: kind, Stage: 0, Text: fmt.Sprintf("There is a rattle on the %s string. Aim for a clean ring there.", s)},
			{Kind: kind, Stage: 1, Text: fmt.Sprintf("Press the %s string a little closer to the fret wire.", s)},
			{Kind: kind, Stage: 2, Text: "Ease the pressure on. Enough to ring, no more than that."},
		}
	case KindUnevenStrum:
		return []Cue{
			{Kind: kind, Stage: 0, Text: "Even the beat out. Count one and two and three and four."},
			{Kind: kind, Stage: 1, Text: "Keep the down strums and the up strums the same distance apart."},
		}
	}
	return nil
}

// Policy is stateless; all the history it needs arrives in the Observation.
// Keeping it stateless means the lesson session stays the single owner of
// progress and the policy can be unit tested per strum.
type Policy struct {
	Bandwidth float64
	Margin    float64
	MinGap    int
	QuietAt   int
}

// DefaultPolicy returns the tuned defaults.
func DefaultPolicy() Policy {
	return Policy{Bandwidth: BandwidthConfidence, Margin: AmbiguityMargin, MinGap: MinStrumsBetweenCues, QuietAt: QuietAfterClean}
}

// Decide returns whether to speak and what to say for one strum.
func (p Policy) Decide(obs Observation, shape *ChordShape, moves []FingerMove) Decision {
	if obs.Kind == KindNone {
		return Decision{Reason: "clean strum: silence is the reward"}
	}
	// Bandwidth: a low-confidence match is not evidence of a mistake.
	if obs.Kind == KindWrongChord && obs.Confidence < p.Bandwidth {
		return Decision{Reason: fmt.Sprintf("below bandwidth (%.2f < %.2f): not asserted", obs.Confidence, p.Bandwidth)}
	}
	// Ambiguity: if the target is nearly tied with the winner, the student is
	// probably close, so naming a different chord would be misleading.
	if obs.Kind == KindWrongChord && obs.RunnerUp == obs.Target &&
		obs.Confidence-obs.RunnerUpScore < p.Margin {
		return Decision{Reason: "ambiguous between target and detection: staying quiet"}
	}
	// Reduced frequency: keep a gap between corrections.
	if obs.StrumsSinceCue < p.MinGap {
		return Decision{Reason: fmt.Sprintf("spacing: %d strums since last cue", obs.StrumsSinceCue)}
	}
	// Guidance: once they are playing cleanly, stop coaching.
	if obs.CleanSinceCue >= p.QuietAt {
		return Decision{Reason: fmt.Sprintf("quiet after %d clean strums", obs.CleanSinceCue)}
	}

	chain := cueChain(obs.Kind, obs.Target, obs.Detected, shape, obs.StringIdx, obs.BassNote, moves, obs.TargetName, obs.DetectedName)
	if len(chain) == 0 {
		return Decision{Reason: "no cue for this error kind"}
	}
	stage := obs.AttemptsThisKind - 1
	if stage < 0 {
		stage = 0
	}
	if stage >= len(chain) {
		stage = len(chain) - 1
	}
	cue := chain[stage]
	cue.ID = string(obs.Kind) + "/" + fmt.Sprint(stage)
	return Decision{Speak: true, Cue: cue, Reason: fmt.Sprintf("stage %d of %d", stage, len(chain))}
}

// CueCatalog exposes every cue the policy can say, for the UI and for review.
func CueCatalog(shapes map[string]ChordShape) []Cue {
	var out []Cue
	seen := map[string]bool{}
	for _, name := range []string{"C_Major", "G_Major", "D_Major", "E_Minor", "A_Minor", "E_Major", "A_Major", "D_Minor"} {
		shape, ok := shapes[name]
		if !ok {
			continue
		}
		// A representative wrong-chord case: the previous chord in the curriculum.
		for _, from := range []string{"E_Minor", "A_Minor", "G_Major", "C_Major"} {
			if from == name {
				continue
			}
			prev, ok := shapes[from]
			if !ok {
				continue
			}
			out = append(out, cueChain(KindWrongChord, name, from, &shape, -1, "", DiffShapes(prev, shape))...)
			break
		}
		for _, k := range []Kind{KindWrongBass, KindMutedString, KindBuzz} {
			out = append(out, cueChain(k, name, "", &shape, 1, "A2", nil)...)
		}
	}
	out = append(out, cueChain(KindUnevenStrum, "", "", nil, -1, "", nil)...)
	deduped := out[:0]
	for _, c := range out {
		if seen[c.Text] {
			continue
		}
		seen[c.Text] = true
		deduped = append(deduped, c)
	}
	out = deduped
	for i := range out {
		out[i].ID = string(out[i].Kind) + "/" + fmt.Sprint(out[i].Stage)
	}
	return out
}
