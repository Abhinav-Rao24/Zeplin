package transport

import (
	"sync/atomic"
	"time"
)

// AgentState represents the current conversational phase of the Zeplin agent.
type AgentState int32

const (
	// StateListening: the user is (potentially) speaking; local VAD is evaluating incoming audio.
	StateListening AgentState = iota
	// StateThinking: the Groq LLM stream is active and generating tokens.
	StateThinking
	// StateSpeaking: Deepgram TTS is actively sending audio frames downstream to LiveKit.
	StateSpeaking
)

// String returns a human-readable label for the state.
func (s AgentState) String() string {
	switch s {
	case StateListening:
		return "Listening"
	case StateThinking:
		return "Thinking"
	case StateSpeaking:
		return "Speaking"
	default:
		return "Unknown"
	}
}

// AgentStateMachine is a thread-safe, lock-free agent state machine backed by atomic.Int32.
// It replaces the pair of isBrainActive / isPacingActive atomic.Bool flags with a single
// explicitly-typed state so the entire system can reason about the agent's phase uniformly.
type AgentStateMachine struct {
	state         atomic.Int32
	speakingSince atomic.Int64 // UnixNano when the agent last entered Speaking
	lastSpokeAt   atomic.Int64 // UnixNano timestamp of when agent last pushed spoken audio
}

// Set atomically transitions to the given state.
func (m *AgentStateMachine) Set(s AgentState) {
	if s == StateSpeaking && m.state.Load() != int32(StateSpeaking) {
		m.speakingSince.Store(time.Now().UnixNano())
	}
	m.state.Store(int32(s))
}

// SpeakingSince reports when the agent last began speaking, or the zero time.
func (m *AgentStateMachine) SpeakingSince() time.Time {
	v := m.speakingSince.Load()
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(0, v)
}

// Get returns the current agent state.
func (m *AgentStateMachine) Get() AgentState {
	return AgentState(m.state.Load())
}

// Is returns true if the current state matches s.
func (m *AgentStateMachine) Is(s AgentState) bool {
	return m.Get() == s
}

// IsSpeakingOrThinking returns true if the agent is actively processing an LLM response or playing audio.
func (m *AgentStateMachine) IsSpeakingOrThinking() bool {
	st := m.Get()
	return st == StateThinking || st == StateSpeaking
}

// RecordSpokeNow records the current timestamp as active speech emission.
func (m *AgentStateMachine) RecordSpokeNow() {
	m.lastSpokeAt.Store(time.Now().UnixNano())
}

// TimeSinceSpoke returns the elapsed duration since the agent last emitted spoken audio.
func (m *AgentStateMachine) TimeSinceSpoke() time.Duration {
	t := m.lastSpokeAt.Load()
	if t == 0 {
		return 1000 * time.Hour
	}
	return time.Since(time.Unix(0, t))
}
