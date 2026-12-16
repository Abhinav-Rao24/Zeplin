package coach

import (
	"strings"
	"testing"
)

func shapes() map[string]ChordShape {
	return map[string]ChordShape{
		"E_Minor": {Name: "E_Minor", Frets: []int{0, 2, 2, 0, 0, 0}, Finger: []int{0, 2, 3, 0, 0, 0}},
		"A_Minor": {Name: "A_Minor", Frets: []int{-1, 0, 2, 2, 1, 0}, Finger: []int{0, 0, 2, 3, 1, 0}},
		"C_Major": {Name: "C_Major", Frets: []int{-1, 3, 2, 0, 1, 0}, Finger: []int{0, 3, 2, 0, 1, 0}},
		"G_Major": {Name: "G_Major", Frets: []int{3, 2, 0, 0, 0, 3}, Finger: []int{2, 1, 0, 0, 0, 3}},
	}
}

func TestCleanStrumStaysSilent(t *testing.T) {
	p := DefaultPolicy()
	d := p.Decide(Observation{Kind: KindNone}, nil, nil)
	if d.Speak {
		t.Fatalf("expected silence on a clean strum, got %q", d.Cue.Text)
	}
}

func TestBelowBandwidthIsNotAsserted(t *testing.T) {
	p := DefaultPolicy()
	d := p.Decide(Observation{
		Kind: KindWrongChord, Target: "C_Major", Detected: "G_Major",
		Confidence: 0.55, AttemptsThisKind: 1, StrumsSinceCue: 10,
	}, nil, nil)
	if d.Speak {
		t.Fatalf("a 0.55 match must not be called a wrong chord, got %q", d.Cue.Text)
	}
	if !strings.Contains(d.Reason, "bandwidth") {
		t.Errorf("reason should name the bandwidth gate, got %q", d.Reason)
	}
}

func TestNearTieWithTargetIsAmbiguous(t *testing.T) {
	p := DefaultPolicy()
	d := p.Decide(Observation{
		Kind: KindWrongChord, Target: "A_Minor", Detected: "C_Major",
		Confidence: 0.80, RunnerUp: "A_Minor", RunnerUpScore: 0.77,
		AttemptsThisKind: 1, StrumsSinceCue: 10,
	}, nil, nil)
	if d.Speak {
		t.Fatalf("a 0.03 margin against the target is ambiguous, got %q", d.Cue.Text)
	}
}

func TestReducedFrequencySpacing(t *testing.T) {
	p := DefaultPolicy()
	d := p.Decide(Observation{
		Kind: KindWrongChord, Target: "C_Major", Detected: "G_Major",
		Confidence: 0.9, AttemptsThisKind: 1, StrumsSinceCue: 1,
	}, nil, nil)
	if d.Speak {
		t.Fatalf("expected spacing to hold the cue back, got %q", d.Cue.Text)
	}
	d = p.Decide(Observation{
		Kind: KindWrongChord, Target: "C_Major", Detected: "G_Major",
		Confidence: 0.9, AttemptsThisKind: 1, StrumsSinceCue: 2,
	}, nil, nil)
	if !d.Speak {
		t.Fatalf("expected a cue after the gap cleared, reason %q", d.Reason)
	}
}

func TestQuietOncePlayingCleanly(t *testing.T) {
	p := DefaultPolicy()
	d := p.Decide(Observation{
		Kind: KindBuzz, StringIdx: 1, Confidence: 0.9,
		AttemptsThisKind: 1, StrumsSinceCue: 6, CleanSinceCue: 3,
	}, nil, nil)
	if d.Speak {
		t.Fatalf("three clean strums should buy silence, got %q", d.Cue.Text)
	}
}

func TestEscalationWalksTheChain(t *testing.T) {
	p := DefaultPolicy()
	sh := shapes()["A_Minor"]
	moves := DiffShapes(shapes()["E_Minor"], sh)
	var texts []string
	for attempt := 1; attempt <= 4; attempt++ {
		d := p.Decide(Observation{
			Kind: KindWrongChord, Target: "A_Minor", Detected: "E_Minor",
			Confidence: 0.9, AttemptsThisKind: attempt, StrumsSinceCue: 5,
		}, &sh, moves)
		if !d.Speak {
			t.Fatalf("attempt %d should speak, reason %q", attempt, d.Reason)
		}
		if d.Cue.Stage != attempt-1 {
			t.Errorf("attempt %d gave stage %d", attempt, d.Cue.Stage)
		}
		texts = append(texts, d.Cue.Text)
	}
	if len(moves) == 1 && !strings.Contains(texts[1], moves[0].FingerStr) {
		t.Errorf("stage 1 should name the finger that moves, got %q", texts[1])
	}
	for i := 1; i < len(texts); i++ {
		if texts[i] == texts[i-1] {
			t.Errorf("stage %d repeats stage %d verbatim: %q", i, i-1, texts[i])
		}
	}
}

func TestWrongChordNeverScolds(t *testing.T) {
	p := DefaultPolicy()
	sh := shapes()["C_Major"]
	d := p.Decide(Observation{
		Kind: KindWrongChord, Target: "C_Major", Detected: "G_Major",
		Confidence: 0.95, AttemptsThisKind: 1, StrumsSinceCue: 9,
	}, &sh, DiffShapes(shapes()["G_Major"], sh))
	if !d.Speak {
		t.Fatalf("expected a cue, reason %q", d.Reason)
	}
	for _, banned := range []string{"wrong", "no", "again.", "not "} {
		if strings.Contains(strings.ToLower(d.Cue.Text), banned) {
			t.Errorf("cue should correct, not scold; %q contains %q", d.Cue.Text, banned)
		}
	}
}

func TestDiffShapesFindsTheMovingStrings(t *testing.T) {
	moves := DiffShapes(shapes()["E_Minor"], shapes()["A_Minor"])
	if len(moves) != 4 {
		t.Fatalf("E minor to A minor moves 4 strings, got %d: %+v", len(moves), moves)
	}
	// Low E goes from ringing open to muted: that is the bass-string fix.
	if moves[0].StringIdx != 0 || moves[0].ToFret != -1 {
		t.Errorf("first move should mute the low E, got %+v", moves[0])
	}
}

func TestEveryCueIsShortEnoughToSpeak(t *testing.T) {
	cat := CueCatalog(shapes())
	if len(cat) < 20 {
		t.Fatalf("expected a full catalog, got %d cues", len(cat))
	}
	for _, c := range cat {
		if n := len(strings.Fields(c.Text)); n > 16 {
			t.Errorf("cue %s is %d words, too long to speak while someone plays: %q", c.ID, n, c.Text)
		}
		if strings.ContainsAny(c.Text, "*_#") {
			t.Errorf("cue %s contains markup: %q", c.ID, c.Text)
		}
	}
}

func TestCueIDsAreUniquePerStage(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range CueCatalog(shapes()) {
		key := c.ID + "|" + c.Text
		if seen[key] {
			t.Errorf("duplicate cue %q", key)
		}
		seen[key] = true
	}
}
