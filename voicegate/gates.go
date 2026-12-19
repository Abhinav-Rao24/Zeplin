// Package voicegate holds every rule that decides whether audio may reach
// speech-to-text, and whether a transcript may become a turn or an interruption.
//
// It exists because those rules were scattered inline in the WebRTC loop, with
// no names and no tests, and they got this wrong in a way a user feels: a guitar
// strum is loud broadband energy, WebRTC VAD calls it speech, Deepgram
// transcribes something, and the tutor answers words nobody said — then
// interrupts itself with them.
//
// Everything here is a pure function of named constants, published to the client
// through /api/status so the numbers are visible instead of magic.
package voicegate

import (
	"strings"
	"time"
)

// Gates are the thresholds. One struct, one default, one place to change them.
type Gates struct {
	// VADMinRMS is the absolute floor for treating a frame as voice. A strum
	// peaks at 400-3000 RMS, so this has to sit well above a strum's envelope
	// for the VAD alone to mean anything; the chord-onset gate below is the
	// real defence.
	VADMinRMS int
	// SpeechHoldMs is how long speech must persist before a segment opens.
	SpeechHoldMs int
	// ChordOnsetSuppressMs is the window after any chord onset during which no
	// audio is sent to STT at all.
	ChordOnsetSuppressMs int
	// BargeInMinConfidence is the Deepgram confidence a FINAL transcript needs
	// before it may interrupt the agent.
	BargeInMinConfidence float64
	// MinUtteranceMs drops short fragments (coughs, pick noise, single words of
	// hallucination) unless push-to-talk is held, where intent is explicit.
	MinUtteranceMs int
	// StabilityTimerMs is how long an unchanged interim transcript waits before
	// it is treated as a turn. Only used when push-to-talk is held; otherwise a
	// turn requires a final.
	StabilityTimerMs int
	// PushToTalkDefault is whether the app starts with push-to-talk on.
	PushToTalkDefault bool
	// SpeechHangoverMs keeps a speech segment open after the last voiced frame,
	// so the gaps between words do not leak chord events from a talking voice.
	SpeechHangoverMs int
	// BargeInGraceMs is the window at the start of an agent utterance in which
	// nothing may interrupt: the first syllables are exactly where speaker bleed
	// and the echo tail are loudest, and cutting in there produced the loop where
	// the agent interrupted itself.
	BargeInGraceMs int
	// BargeInMinWords is the number of recognised words a transcript needs before
	// it may interrupt. One recognised word is not a deliberate interruption.
	BargeInMinWords int
	// BargeInMinSpeechMs is how long a new speech segment must last before it may
	// cut the agent off.
	BargeInMinSpeechMs int
	// EchoSimilarityFloor is the content-word overlap above which a transcript is
	// treated as the agent's own voice coming back through the speakers.
	EchoSimilarityFloor float64
}

// Default returns the shipped thresholds.
func Default() Gates {
	return Gates{
		VADMinRMS:            1200,
		SpeechHoldMs:         300,
		ChordOnsetSuppressMs: 800,
		BargeInMinConfidence: 0.55,
		MinUtteranceMs:       350,
		StabilityTimerMs:     900,
		PushToTalkDefault:    true,
		SpeechHangoverMs:     700,
		BargeInMinSpeechMs:   400,
		BargeInGraceMs:       500,
		BargeInMinWords:      2,
		EchoSimilarityFloor:  0.6,
	}
}

// Echo is the decision about whether a transcript is the agent hearing itself.
type Echo struct {
	Drop       bool
	Similarity float64
	Matched    string
}

// stopWords are ignored when comparing content, so "do you hear me" is not
// matched against a line that merely contains those words.
var stopWords = map[string]bool{
	"the": true, "a": true, "an": true, "and": true, "or": true, "to": true,
	"of": true, "is": true, "it": true, "in": true, "on": true, "for": true,
	"you": true, "i": true, "me": true, "my": true, "your": true, "do": true,
	"does": true, "did": true, "can": true, "will": true, "be": true, "that": true,
	"this": true, "so": true, "we": true, "let": true, "us": true, "its": true,
}

func contentWords(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	}) {
		if len(w) >= 2 && !stopWords[w] {
			out = append(out, w)
		}
	}
	return out
}

// Echo decides whether a transcript is the agent's own speech returning through
// the microphone. It compares content words against the most recent spoken
// lines, so it covers barge-in as well as turn dispatch: an echo must never do
// either.
func (g Gates) Echo(transcript string, recent []string) Echo {
	cand := contentWords(transcript)
	if len(cand) == 0 {
		return Echo{}
	}
	best := Echo{}
	for _, line := range recent {
		ref := contentWords(line)
		if len(ref) == 0 {
			continue
		}
		set := make(map[string]bool, len(ref))
		for _, w := range ref {
			set[w] = true
		}
		hits := 0
		for _, w := range cand {
			if set[w] {
				hits++
			}
		}
		sim := float64(hits) / float64(len(cand))
		if sim > best.Similarity {
			best = Echo{Similarity: sim, Matched: line}
		}
	}
	// A two-word content phrase repeated verbatim from a recent line is a strong
	// echo signal even when the transcript is short or the rest is hallucinated:
	// "Welcome back" out of "Welcome back, take a look at the fretboard" is the
	// agent hearing itself, not a student saying hello.
	if !best.Drop {
		norm := " " + strings.Join(contentWords(transcript), " ") + " "
		for _, line := range recent {
			words := contentWords(line)
			for i := 0; i+1 < len(words); i++ {
				if strings.Contains(norm, " "+words[i]+" "+words[i+1]+" ") {
					best.Drop = true
					best.Similarity = 1
					best.Matched = line
					return best
				}
			}
		}
	}
	best.Drop = best.Similarity >= g.EchoSimilarityFloor
	return best
}

// Frame describes one 20 ms slice of microphone audio.
type Frame struct {
	RMS           int
	VADActive     bool
	AgentSpeaking bool
	InEchoTail    bool
	// SinceChordOnset is the time since the last chord detection event; a
	// negative value means no chord has been heard yet.
	SinceChordOnset time.Duration
	TalkHeld        bool
	PushToTalk      bool
}

// SendToSTT reports whether this frame's audio may be streamed to speech-to-text.
func (g Gates) SendToSTT(f Frame) bool {
	// A strum must never be transcribed, in any mode.
	if f.SinceChordOnset >= 0 && f.SinceChordOnset < time.Duration(g.ChordOnsetSuppressMs)*time.Millisecond {
		return false
	}
	// Push-to-talk: the student decides when the microphone is a microphone.
	if f.PushToTalk && !f.TalkHeld {
		return false
	}
	// Speaker bleed: never stream the agent's own voice back, unless the student
	// is holding the talk key, which is an explicit interruption.
	if f.AgentSpeaking || f.InEchoTail {
		return f.TalkHeld
	}
	if f.PushToTalk {
		return true
	}
	return f.VADActive && f.RMS >= g.VADMinRMS
}

// SpeechActive reports whether the VAD has held long enough to call this speech,
// given how many consecutive positive frames have been seen and the frame length.
func (g Gates) SpeechActive(consecutiveFrames, frameMs int) bool {
	if frameMs <= 0 {
		frameMs = 20
	}
	return consecutiveFrames*frameMs >= g.SpeechHoldMs
}

// Transcript describes one STT result.
type Transcript struct {
	// SpeechStartedAt is when the current speech segment began, and
	// AgentStartedSpeakingAt is when the agent last began talking. Speech that
	// was already in progress when the agent started must never interrupt it:
	// that is what cut every coaching line off within a second.
	SpeechStartedAt        time.Time
	AgentStartedSpeakingAt time.Time
	IsFinal                bool
	Confidence             float64
	DurationMs             int
	TalkHeld               bool
	PushToTalk             bool
	AgentBusy              bool // speaking or thinking
	SinceChordOnset        time.Duration
	// AgentSpeaking is true only while the agent is emitting audio. Half duplex:
	// no transcript becomes a turn then, because the microphone is hearing the
	// agent through the speakers.
	AgentSpeaking bool
	// SustainedVoice is true when the VAD has held above threshold long enough to
	// be a person talking over the agent, which is what allows a barge-in.
	SustainedVoice bool
	// Transcript and RecentSpeech feed the echo fingerprint.
	Transcript   string
	RecentSpeech []string
}

// wordCount counts recognised words, ignoring punctuation-only fragments.
func wordCount(text string) int {
	n := 0
	for _, f := range strings.Fields(text) {
		trimmed := strings.Trim(f, ".,!?;:\"'()[]")
		if trimmed != "" {
			n++
		}
	}
	return n
}

// Accept reports whether a transcript becomes a conversational turn, and
// whether it may interrupt the agent mid-answer.
func (g Gates) Accept(t Transcript) (turn bool, bargeIn bool) {
	// Nothing heard while a strum is in flight is trusted.
	if t.SinceChordOnset >= 0 && t.SinceChordOnset < time.Duration(g.ChordOnsetSuppressMs)*time.Millisecond {
		return false, false
	}
	// Short fragments are noise unless the student is deliberately talking.
	if !t.TalkHeld && t.DurationMs < g.MinUtteranceMs {
		return false, false
	}
	bargeAllowed := t.AgentBusy &&
		!t.SpeechStartedAt.IsZero() && !t.AgentStartedSpeakingAt.IsZero() &&
		t.SpeechStartedAt.After(t.AgentStartedSpeakingAt) &&
		time.Since(t.SpeechStartedAt) >= time.Duration(g.BargeInMinSpeechMs)*time.Millisecond &&
		time.Since(t.AgentStartedSpeakingAt) >= time.Duration(g.BargeInGraceMs)*time.Millisecond &&
		t.SustainedVoice && wordCount(t.Transcript) >= g.BargeInMinWords

	echo := g.Echo(t.Transcript, t.RecentSpeech)
	if echo.Drop {
		return false, false
	}
	// Half duplex while the agent speaks: audio is still transcribed so a real
	// interruption can be recognised, but it never becomes a turn.
	if t.AgentSpeaking {
		return false, bargeAllowed && t.SustainedVoice && t.IsFinal &&
			t.Confidence >= g.BargeInMinConfidence
	}
	if t.IsFinal {
		if t.Confidence < g.BargeInMinConfidence && t.AgentBusy {
			// A low-confidence final may still be a turn, but it must not cut the
			// agent off: that is how it talked itself into a loop.
			return true, false
		}
		return true, bargeAllowed && t.Confidence >= g.BargeInMinConfidence
	}
	// A partial only counts when push-to-talk is held: there the student has
	// explicitly asked to be heard, so the stability timer may finalise it.
	if t.PushToTalk && t.TalkHeld {
		return true, bargeAllowed && t.Confidence >= g.BargeInMinConfidence
	}
	return false, false
}
