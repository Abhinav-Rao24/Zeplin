package lessons

import (
	"fmt"
	"strings"
)

// Copy is every line Zeplin says out loud, in one place, with one switch.
//
// The switch is whether this build can hear words. Without a speech-to-text
// provider it cannot: the microphone is only ever listening for a guitar. So
// the local script asks the student to play and nothing else, and the
// conversational script (greetings, "do you hear me", anything that invites a
// reply) is only ever used when the voice path is actually available.
//
// Copy is deliberately plain data with tests: a line that assumes a capability
// the build does not have is a bug a user will hit in the first ten seconds.
type Copy struct {
	// VoiceInput reports whether speech recognition is wired up.
	VoiceInput bool
}

func (c Copy) greeting(resumed bool) string {
	if c.VoiceInput {
		if resumed {
			return "Welcome back! Take a look at the fretboard and give it a strum whenever you're ready."
		}
		return "Hey! I'm Zeplin, your guitar co-pilot. Check out the chord diagram on screen and strum when you feel ready."
	}
	if resumed {
		return "Welcome back. The fretboard is on screen. Strum when you're ready."
	}
	return "Zeplin here. The chord diagram is on screen. Strum when you're ready."
}

// Greeting is the first line of a session.
func (c Copy) Greeting(resumed bool) string { return c.greeting(resumed) }

// NextChord introduces a new chord.
func (c Copy) NextChord(display string) string {
	return fmt.Sprintf("Moving on to %s. Check the diagram and strum when ready.", display)
}

// NextTransition introduces a two-chord drill, with an optional anchor cue.
func (c Copy) NextTransition(first, second, anchorCue string) string {
	base := fmt.Sprintf("Moving on to %s to %s.", first, second)
	if anchorCue != "" {
		return base + " " + anchorCue
	}
	return base
}

// LearnedChord celebrates a completed chord.
func (c Copy) LearnedChord(display string) string {
	return fmt.Sprintf("Excellent. Now let's learn %s.", display)
}

// LearnedTransition celebrates a completed transition drill.
func (c Copy) LearnedTransition(first, second, anchorCue string) string {
	base := fmt.Sprintf("Excellent. Now let's switch between %s and %s.", first, second)
	if anchorCue != "" {
		return base + " " + anchorCue
	}
	return base
}

// SwitchChord acknowledges a chord change the student asked for on screen.
func (c Copy) SwitchChord(display string) string {
	return fmt.Sprintf("Switching to %s. Strum all strings cleanly.", display)
}

// AllDone ends the curriculum.
func (c Copy) AllDone() string {
	if c.VoiceInput {
		return "You've completed all the beginner chords. Excellent work!"
	}
	return "That's every beginner chord. Play them in any order you like."
}

// FinalStep is spoken when the last step is already complete.
func (c Copy) FinalStep() string {
	if c.VoiceInput {
		return "You've already completed all beginner chords — amazing work!"
	}
	return "That's every beginner chord already. Play them in any order you like."
}

// TuningResult reports a tuning measurement.
func (c Copy) TuningResult(offsetCents float64, flat bool) string {
	dir := "sharp"
	if flat {
		dir = "flat"
	}
	return fmt.Sprintf("Your guitar is about %.0f cents %s. Tune it before we start.", offsetCents, dir)
}

// TuningOK is spoken when the tuning is close enough.
func (c Copy) TuningOK() string {
	return "Tuning looks good. Let's begin."
}

// GuitarOnlyNote is the single line shown if a student tries to talk to a build
// that cannot hear words. It is shown once per session, never repeated.
func (c Copy) GuitarOnlyNote() string {
	return "I can only hear the guitar in this mode. Talking to me needs the voice keys."
}

// conversationalMarkers are the phrases that assume Zeplin can hear words. The
// local script must contain none of them; the test enforces it.
var conversationalMarkers = []string{
	"?", "hear me", "hello", "hi ", "talk", "say ", "tell me", "ask me",
	"i'm listening", "welcome back!", "who are you", "let's chat",
}

// IsConversational reports whether a line assumes the build can hear words.
func IsConversational(line string) bool {
	l := strings.ToLower(line)
	for _, m := range conversationalMarkers {
		if strings.Contains(l, m) {
			return true
		}
	}
	return false
}
