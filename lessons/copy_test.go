package lessons

import (
	"strings"
	"testing"
)

// The whole point: with no speech input, nothing Zeplin says may invite a
// spoken reply. This test walks every line the local script can produce.
func TestLocalScriptNeverAsksForSpeech(t *testing.T) {
	c := Copy{VoiceInput: false}
	lines := map[string]string{
		"greeting":             c.Greeting(false),
		"greeting-resumed":     c.Greeting(true),
		"next-chord":           c.NextChord("C major"),
		"next-transition":      c.NextTransition("E minor", "A minor", "Keep your finger planted."),
		"next-transition-bare": c.NextTransition("E minor", "A minor", ""),
		"learned-chord":        c.LearnedChord("G major"),
		"learned-transition":   c.LearnedTransition("G major", "C major", ""),
		"switch-chord":         c.SwitchChord("D major"),
		"all-done":             c.AllDone(),
		"final-step":           c.FinalStep(),
		"tuning-bad":           c.TuningResult(31, true),
		"tuning-ok":            c.TuningOK(),
	}
	for name, line := range lines {
		if line == "" {
			t.Errorf("%s is empty", name)
			continue
		}
		if IsConversational(line) {
			t.Errorf("%s assumes speech input: %q", name, line)
		}
		if strings.Contains(strings.ToLower(line), "zeplin here. the chord") && name != "greeting" {
			t.Errorf("unexpected greeting copy in %s", name)
		}
	}
}

// With the voice path on, the conversational copy must stay exactly as it was.
func TestVoiceScriptKeepsConversationalCopy(t *testing.T) {
	c := Copy{VoiceInput: true}
	greeting := c.Greeting(false)
	if !strings.Contains(greeting, "I'm Zeplin") || !strings.Contains(greeting, "strum when you feel ready") {
		t.Errorf("voice greeting changed: %q", greeting)
	}
	if resumed := c.Greeting(true); !strings.Contains(resumed, "Welcome back!") {
		t.Errorf("voice resumed greeting changed: %q", resumed)
	}
	if done := c.AllDone(); !strings.Contains(done, "Excellent work") {
		t.Errorf("voice completion line changed: %q", done)
	}
}

// The guitar-only note is the one place that talks about the limitation, and it
// must be a statement, not a question.
func TestGuitarOnlyNoteIsOnePlainSentence(t *testing.T) {
	note := Copy{VoiceInput: false}.GuitarOnlyNote()
	if strings.Contains(note, "?") {
		t.Errorf("note must not be a question: %q", note)
	}
	if n := len(strings.Fields(note)); n > 20 {
		t.Errorf("note is %d words, too long to read at a glance: %q", n, note)
	}
	if !strings.Contains(strings.ToLower(note), "guitar") || !strings.Contains(strings.ToLower(note), "keys") {
		t.Logf("note: %q", note)
		t.Errorf("note should say it hears the guitar and that voice needs keys: %q", note)
	}
}

func TestConversationalDetector(t *testing.T) {
	cases := map[string]bool{
		"Do you hear me?":                 true,
		"Hello there, let's chat":         true,
		"I'm listening, tell me more":     true,
		"Strum when you're ready.":        false,
		"The chord diagram is on screen.": false,
	}
	for line, want := range cases {
		if got := IsConversational(line); got != want {
			t.Errorf("IsConversational(%q) = %v, want %v", line, got, want)
		}
	}
}
