package transport

import "testing"

// One question must be one turn. These are the exact shapes Deepgram produced on
// his machine: the first final carries the whole utterance, and later finals are
// its tail, re-finalised as he kept talking.
func TestRepeatedFinalsAreNotNewTurns(t *testing.T) {
	first := "Welcome back. Do you hear me? Do you hear me? Who you hear"
	cases := []struct {
		candidate string
		want      bool
	}{
		{"Welcome back. Do you hear me? Do you hear me? Who you hear", true},
		{"do you hear me? do you hear me? who you hear", true},
		{"Who you hear", true},
		{"Do you hear me", true},
		{"yes I can hear you now", false},
		{"what chord is this", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isRepeatUtterance(c.candidate, first); got != c.want {
			t.Errorf("isRepeatUtterance(%q) = %v, want %v", c.candidate, got, c.want)
		}
	}
}

func TestDistinctQuestionsAreNotRepeats(t *testing.T) {
	if isRepeatUtterance("what is a fretboard", "how do I tune the guitar") {
		t.Fatal("two different questions must both become turns")
	}
}
