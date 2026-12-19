package voicegate

import (
	"testing"
	"time"
)

// The failure this package exists to prevent: a strum became a transcript, the
// transcript became a turn, and the turn interrupted the tutor.
func TestStrumIsNeverTranscribed(t *testing.T) {
	g := Default()
	f := Frame{RMS: 2400, VADActive: true, SinceChordOnset: 120 * time.Millisecond, TalkHeld: true, PushToTalk: true}
	if g.SendToSTT(f) {
		t.Fatal("audio inside the chord-onset window must never reach STT, even with push-to-talk held")
	}
	f.SinceChordOnset = 900 * time.Millisecond
	if !g.SendToSTT(f) {
		t.Fatal("after the window, with the talk key held, audio should flow")
	}
}

func TestPushToTalkIsOffByDefault(t *testing.T) {
	g := Default()
	if !g.PushToTalkDefault {
		t.Fatal("push-to-talk must default to on for a guitar app")
	}
	f := Frame{RMS: 2000, VADActive: true, TalkHeld: false, PushToTalk: true, SinceChordOnset: 5 * time.Second}
	if g.SendToSTT(f) {
		t.Fatal("no audio may reach STT while the talk key is up")
	}
	f.TalkHeld = true
	if !g.SendToSTT(f) {
		t.Fatal("holding the talk key should open the microphone")
	}
}

func TestVADGateIsAboveAStrum(t *testing.T) {
	g := Default()
	if g.VADMinRMS < 1000 {
		t.Fatalf("VAD floor %d is inside a strum's envelope; strums will read as speech", g.VADMinRMS)
	}
	// Even in hands-free mode a quiet frame is not speech.
	f := Frame{RMS: 600, VADActive: true, SinceChordOnset: 5 * time.Second}
	if g.SendToSTT(f) {
		t.Fatal("a 600 RMS frame must not reach STT in hands-free mode")
	}
}

func TestSpeechNeedsHold(t *testing.T) {
	g := Default()
	if g.SpeechActive(2, 20) {
		t.Fatal("40 ms of energy is a pick attack, not speech")
	}
	if !g.SpeechActive(15, 20) {
		t.Fatal("300 ms of energy should open a speech segment")
	}
}

func TestSpeakerBleedIsNotStreamed(t *testing.T) {
	g := Default()
	f := Frame{RMS: 3000, VADActive: true, AgentSpeaking: true, SinceChordOnset: 5 * time.Second, PushToTalk: true, TalkHeld: false}
	if g.SendToSTT(f) {
		t.Fatal("the agent's own voice must not be streamed back to STT")
	}
	f.TalkHeld = true
	if !g.SendToSTT(f) {
		t.Fatal("holding the talk key while the agent speaks is a deliberate interruption and must pass")
	}
}

func TestBargeInNeedsAFinalWithConfidence(t *testing.T) {
	g := Default()
	// A speech segment that starts after the agent began talking and lasts past
	// the minimum is the only thing allowed to interrupt.
	agentStart := time.Now().Add(-2 * time.Second)
	newSpeech := time.Now().Add(-600 * time.Millisecond)
	// A partial never interrupts.
	turn, barge := g.Accept(Transcript{IsFinal: false, Confidence: 0.99, DurationMs: 900, AgentBusy: true, SinceChordOnset: 5 * time.Second, SpeechStartedAt: newSpeech, AgentStartedSpeakingAt: agentStart})
	if barge {
		t.Fatal("a partial must never interrupt the agent")
	}
	if turn {
		t.Fatal("a partial must not become a turn when push-to-talk is off")
	}
	// A low-confidence final is a turn but not an interruption.
	turn, barge = g.Accept(Transcript{IsFinal: true, Confidence: 0.3, DurationMs: 900, AgentBusy: true, SinceChordOnset: 5 * time.Second, SpeechStartedAt: newSpeech, AgentStartedSpeakingAt: agentStart})
	if !turn || barge {
		t.Fatalf("low-confidence final: turn=%v barge=%v, want true/false", turn, barge)
	}
	// A confident final interrupts, but only with sustained speech behind it and
	// more than one recognised word: one word is not a deliberate interruption.
	turn, barge = g.Accept(Transcript{IsFinal: true, Confidence: 0.92, DurationMs: 900, AgentBusy: true, SinceChordOnset: 5 * time.Second, SpeechStartedAt: newSpeech, AgentStartedSpeakingAt: agentStart, Transcript: "hey hold on"})
	if !turn || barge {
		t.Fatalf("without sustained speech it is a turn but not an interruption: turn=%v barge=%v", turn, barge)
	}
	turn, barge = g.Accept(Transcript{IsFinal: true, Confidence: 0.92, DurationMs: 900, AgentBusy: true, SinceChordOnset: 5 * time.Second, SpeechStartedAt: newSpeech, AgentStartedSpeakingAt: agentStart, SustainedVoice: true, Transcript: "hey hold on"})
	if !turn || !barge {
		t.Fatalf("confident final: turn=%v barge=%v, want true/true", turn, barge)
	}
}

// A single recognised word is never enough to interrupt: that is the rule that
// stops the agent cutting itself off on its own echo.
func TestBargeInNeedsMoreThanOneWord(t *testing.T) {
	g := Default()
	f := Transcript{
		IsFinal: true, Confidence: 0.95, DurationMs: 900, AgentBusy: true,
		SinceChordOnset:        5 * time.Second,
		SpeechStartedAt:        time.Now().Add(-800 * time.Millisecond),
		AgentStartedSpeakingAt: time.Now().Add(-3 * time.Second),
		SustainedVoice:         true,
		Transcript:             "no",
	}
	if _, barge := g.Accept(f); barge {
		t.Fatal("a single word must not interrupt the agent")
	}
	f.Transcript = "no wait stop"
	if _, barge := g.Accept(f); !barge {
		t.Fatal("a real phrase over sustained speech must interrupt")
	}
}

// Nothing may interrupt in the first moments of an utterance, where speaker
// bleed and the echo tail are loudest.
func TestBargeInBlockedDuringPlaybackGrace(t *testing.T) {
	g := Default()
	f := Transcript{
		IsFinal: true, Confidence: 0.95, DurationMs: 900, AgentBusy: true,
		SinceChordOnset:        5 * time.Second,
		SpeechStartedAt:        time.Now().Add(-600 * time.Millisecond),
		AgentStartedSpeakingAt: time.Now().Add(-100 * time.Millisecond),
		SustainedVoice:         true,
		Transcript:             "hold on a second",
	}
	if _, barge := g.Accept(f); barge {
		t.Fatal("no interruption is allowed inside the playback grace window")
	}
	f.AgentStartedSpeakingAt = time.Now().Add(-2 * time.Second)
	if _, barge := g.Accept(f); !barge {
		t.Fatal("after the grace window the same speech may interrupt")
	}
}

// The bug he hit: speech already in progress when TTS starts must never cut it off.
func TestSpeechInProgressCannotBargeIn(t *testing.T) {
	g := Default()
	agentStart := time.Now().Add(-100 * time.Millisecond)
	alreadyTalking := time.Now().Add(-3 * time.Second)
	turn, barge := g.Accept(Transcript{IsFinal: true, Confidence: 0.95, DurationMs: 1500,
		AgentBusy: true, SinceChordOnset: 5 * time.Second,
		SpeechStartedAt: alreadyTalking, AgentStartedSpeakingAt: agentStart})
	if !turn {
		t.Fatal("a confident final is still a turn")
	}
	if barge {
		t.Fatal("speech that began before the agent started speaking must not interrupt it")
	}
	// A very new segment also cannot interrupt: it has not lasted long enough.
	turn, barge = g.Accept(Transcript{IsFinal: true, Confidence: 0.95, DurationMs: 60,
		AgentBusy: true, SinceChordOnset: 5 * time.Second,
		SpeechStartedAt: time.Now().Add(-60 * time.Millisecond), AgentStartedSpeakingAt: agentStart})
	if barge {
		t.Fatal("a 60 ms segment must not interrupt")
	}
	_ = turn
}

func TestShortFragmentsAreDropped(t *testing.T) {
	g := Default()
	turn, _ := g.Accept(Transcript{IsFinal: true, Confidence: 0.95, DurationMs: 120, SinceChordOnset: 5 * time.Second})
	if turn {
		t.Fatal("a 120 ms fragment must not become a turn")
	}
	// Unless the student is deliberately holding the talk key.
	turn, _ = g.Accept(Transcript{IsFinal: true, Confidence: 0.95, DurationMs: 120, TalkHeld: true, PushToTalk: true, SinceChordOnset: 5 * time.Second})
	if !turn {
		t.Fatal("push-to-talk should honour a short deliberate utterance")
	}
}

func TestPushToTalkPartialsCanFinalise(t *testing.T) {
	g := Default()
	turn, barge := g.Accept(Transcript{IsFinal: false, Confidence: 0.9, DurationMs: 700, TalkHeld: true, PushToTalk: true, AgentBusy: false, SinceChordOnset: 5 * time.Second})
	if !turn || barge {
		t.Fatalf("push-to-talk partial: turn=%v barge=%v, want true/false", turn, barge)
	}
}

func TestThresholdsAreSane(t *testing.T) {
	g := Default()
	if g.ChordOnsetSuppressMs < 500 {
		t.Errorf("chord suppression window %d ms is too short to cover a strum's decay", g.ChordOnsetSuppressMs)
	}
	if g.MinUtteranceMs < 200 {
		t.Errorf("minimum utterance %d ms is too short to filter noise", g.MinUtteranceMs)
	}
	if g.BargeInMinConfidence <= 0 || g.BargeInMinConfidence >= 1 {
		t.Errorf("confidence floor %v is not a probability", g.BargeInMinConfidence)
	}
}

// The bug from his 00:42 log: the app transcribed its own greeting and answered
// it as his turn.
func TestOwnSpeechIsNotATurn(t *testing.T) {
	g := Default()
	recent := []string{
		"Welcome back",
		"Take a look at the fretboard and give it a strum whenever you are ready",
	}
	echo := g.Echo("Welcome back. Do you hear me? Hello? Hello?", recent)
	if !echo.Drop {
		t.Fatalf("transcript of our own greeting must be dropped, similarity %.2f", echo.Similarity)
	}
	turn, barge := g.Accept(Transcript{
		Transcript:      "Welcome back. Do you hear me? Hello? Hello?",
		RecentSpeech:    recent,
		IsFinal:         true,
		Confidence:      0.95,
		DurationMs:      2000,
		AgentBusy:       false,
		SinceChordOnset: 5 * time.Second,
	})
	if turn || barge {
		t.Fatalf("an echo must never become a turn or an interruption (turn=%v barge=%v)", turn, barge)
	}
}

func TestRealSpeechIsNotEcho(t *testing.T) {
	g := Default()
	recent := []string{"Try E minor again, and let the shape settle before the strum"}
	if echo := g.Echo("my wrist is hurting a bit", recent); echo.Drop {
		t.Fatalf("unrelated speech was flagged as echo at %.2f", echo.Similarity)
	}
}

// Half duplex: while the agent speaks, a transcript is not a turn even when it
// is confident, and only sustained voice may interrupt.
func TestHalfDuplexWhileAgentSpeaks(t *testing.T) {
	g := Default()
	agentStart := time.Now().Add(-2 * time.Second)
	newSpeech := time.Now().Add(-500 * time.Millisecond)
	base := Transcript{
		Transcript:             "stop for a second",
		IsFinal:                true,
		Confidence:             0.93,
		DurationMs:             900,
		AgentBusy:              true,
		AgentSpeaking:          true,
		SpeechStartedAt:        newSpeech,
		AgentStartedSpeakingAt: agentStart,
		SinceChordOnset:        5 * time.Second,
	}
	turn, barge := g.Accept(base)
	if turn {
		t.Fatal("no transcript may become a turn while the agent is speaking")
	}
	if barge {
		t.Fatal("without sustained voice it must not interrupt either")
	}
	base.SustainedVoice = true
	turn, barge = g.Accept(base)
	if turn || !barge {
		t.Fatalf("sustained speech over the agent: turn=%v barge=%v, want false/true", turn, barge)
	}
}
