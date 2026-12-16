package lessons

import (
	"sort"
	"strings"
	"sync"

	"github.com/Abhinav-Rao24/Zeplin/coach"
	"github.com/Abhinav-Rao24/Zeplin/dsp"
)

// LatencyTracker keeps the server-side decision latency for strums, so the
// app can show a real number instead of a guess. It is a fixed-size ring; the
// percentiles are computed on demand over the retained window.
type LatencyTracker struct {
	mu      sync.Mutex
	samples []float64
	next    int
	full    bool
	last    float64
}

// NewLatencyTracker creates a tracker retaining the last n decision times.
func NewLatencyTracker(n int) *LatencyTracker {
	if n <= 0 {
		n = 256
	}
	return &LatencyTracker{samples: make([]float64, n)}
}

// Record stores one decision duration in milliseconds.
func (t *LatencyTracker) Record(ms float64) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.samples[t.next] = ms
	t.next = (t.next + 1) % len(t.samples)
	if t.next == 0 {
		t.full = true
	}
	t.last = ms
}

// Snapshot returns last/p50/p95 and the number of samples retained.
func (t *LatencyTracker) Snapshot() dsp.LatencyStats {
	if t == nil {
		return dsp.LatencyStats{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	n := t.next
	if t.full {
		n = len(t.samples)
	}
	if n == 0 {
		return dsp.LatencyStats{}
	}
	vals := make([]float64, n)
	copy(vals, t.samples[:n])
	sort.Float64s(vals)
	pct := func(p float64) float64 {
		idx := int(float64(len(vals)-1) * p)
		return vals[idx]
	}
	return dsp.LatencyStats{
		LastDecisionMs: round2(t.last),
		P50DecisionMs:  round2(pct(0.50)),
		P95DecisionMs:  round2(pct(0.95)),
		Samples:        n,
	}
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}

// noteToString maps an open-string note name to its string index (0 = low E).
var noteToString = map[string]int{
	"E2": 0, "A2": 1, "D3": 2, "G3": 3, "B3": 4, "E4": 5,
}

func stringIndexForNote(note string) int {
	if idx, ok := noteToString[strings.ToUpper(strings.TrimSpace(note))]; ok {
		return idx
	}
	return -1
}

// coachDecide runs the feedback policy for one strum. It owns the per-session
// counters the policy needs: how many strums since the last cue, how many of
// those were clean, and how many attempts in a row carried the same error.
func (o *Orchestrator) coachDecide(sess *LessonSession, kind coach.Kind, target, detected string, strIdx int, bassNote string, evt dsp.ChordEvent) coach.Decision {
	sess.mu.Lock()
	if kind != coach.KindNone && kind == sess.LastErrorKind {
		sess.AttemptsThisKind++
	} else {
		sess.AttemptsThisKind = 1
		sess.LastErrorKind = kind
	}
	obs := coach.Observation{
		Kind:             kind,
		Target:           target,
		Detected:         detected,
		TargetName:       displayName(target),
		DetectedName:     displayName(detected),
		Confidence:       evt.Confidence,
		RunnerUp:         evt.RunnerUpChord,
		RunnerUpScore:    evt.RunnerUpScore,
		StringIdx:        strIdx,
		BassNote:         bassNote,
		AttemptsThisKind: sess.AttemptsThisKind,
		StrumsSinceCue:   sess.StrumsSinceCue,
		CleanSinceCue:    sess.CleanSinceCue,
	}
	sess.mu.Unlock()

	shape := ShapeForCoach(target)
	var moves []coach.FingerMove
	if detected != "" && detected != target {
		if from, ok := ShapeOf(detected); ok && shape != nil {
			moves = coach.DiffShapes(from, *shape)
		}
	}
	decision := o.policy.Decide(obs, shape, moves)
	if decision.Speak {
		sess.mu.Lock()
		sess.StrumsSinceCue = 0
		sess.CleanSinceCue = 0
		sess.mu.Unlock()
	}
	return decision
}

// applyCue speaks the decision (if it speaks) and remembers it on the session
// so every later snapshot can show the line the student just heard.
func (o *Orchestrator) applyCue(sess *LessonSession, sessionID string, decision coach.Decision, evt dsp.ChordEvent) (string, bool) {
	if !decision.Speak {
		return "", false
	}
	line := dsp.CoachLine{
		ID:     decision.Cue.ID,
		Kind:   string(decision.Cue.Kind),
		Stage:  decision.Cue.Stage,
		Text:   decision.Cue.Text,
		Reason: decision.Reason,
		AtMs:   eventOnsetMs(evt),
	}
	sess.mu.Lock()
	cp := line
	sess.LastCue = &cp
	sess.mu.Unlock()
	o.speakFor(sessionID, decision.Cue.Text)
	return decision.Cue.Text, true
}
