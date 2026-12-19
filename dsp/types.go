package dsp

// ChordEventVersion is the current wire contract version between the AudioWorklet and Go.
const ChordEventVersion = 3

// ChordEvent is the structured telemetry payload emitted by the browser
// AudioWorklet after a confirmed chord detection passes all three DSP gates
// (RMS energy, spectral centroid, harmonic ratio). It flows to the Go core
// via the LiveKit WebRTC DataChannel.
type ChordEvent struct {
	// Version is the payload schema version (must equal ChordEventVersion).
	Version int `json:"version"`

	// EventID uniquely identifies this event for tracing and deduplication.
	EventID string `json:"event_id"`

	// Event is always "chord_detected" for chord events.
	Event string `json:"event"`

	// OnsetMs is the true strum onset position in the AudioWorklet clock (ms).
	OnsetMs int64 `json:"onset_ms"`

	// TimestampMs is the AudioWorklet's currentTime (in ms) when the chord was emitted.
	TimestampMs int64 `json:"timestamp_ms"`

	// DetectedChord is the matched chord name from the template library,
	// e.g. "G_Major", "A_Minor". Empty if confidence is below threshold.
	DetectedChord string `json:"detected_chord"`

	// BassNote is the bass fundamental note name derived from YIN pitch detection
	// on the low-passed signal (< 400 Hz), e.g. "E2", "C3".
	BassNote string `json:"bass_note"`

	// BassHz is the raw fundamental frequency of the bass note in Hz.
	BassHz float64 `json:"bass_hz"`

	// Confidence is the cosine similarity score between the measured chroma
	// vector and the winning chord template (0.0 – 1.0).
	Confidence float64 `json:"confidence"`

	// Chroma is the 12-bin pitch-class profile of the analysis window,
	// normalized to a maximum of 1.0, in C=0 … B=11 order. It is what the
	// matcher actually saw, so the UI can show which notes are ringing instead
	// of only naming a chord.
	Chroma []float64 `json:"chroma,omitempty"`

	// RunnerUpChord is the second-best template match, and RunnerUpScore its
	// cosine score. A close second means the strum is ambiguous rather than
	// wrong, which the coaching policy needs in order to stay quiet.
	RunnerUpChord string  `json:"runner_up_chord,omitempty"`
	RunnerUpScore float64 `json:"runner_up_score,omitempty"`

	// Inversion is true when the bass note's pitch class doesn't match the
	// chord's expected root — indicating a first or second inversion voicing
	// (e.g., C/E where E2 rings as the lowest note instead of C2).
	Inversion bool `json:"inversion"`

	// TuningOffsetCents is the estimated deviation from A=440 Hz tuning
	// in cents, calibrated at session start. Applied before chroma folding.
	TuningOffsetCents float64 `json:"tuning_offset_cents"`

	// RmsDBFS is the RMS signal level of the analysis window in dBFS.
	// Used internally by Gate 1; included for telemetry/debugging.
	RmsDBFS float64 `json:"rms_dbfs"`

	// SpectralCentroidHz is the energy-weighted mean frequency of the spectrum.
	// Used internally by Gate 2.
	SpectralCentroidHz float64 `json:"spectral_centroid_hz"`

	// HarmonicRatio is the fraction of energy concentrated at harmonic partials.
	// Used internally by Gate 3.
	HarmonicRatio float64 `json:"harmonic_ratio"`

	// StringBandEnergy is the normalized fundamental-band energy for each string [low E -> high e]
	// at the pitch open_freq * 2^(fret/12) for the current shape.
	StringBandEnergy []float64 `json:"string_band_energy"`

	// StringBuzzRatio is the harmonic-to-broadband energy ratio per string [low E -> high e].
	// Low values combined with high broadband energy indicate fret buzz.
	StringBuzzRatio []float64 `json:"string_buzz_ratio"`

	// StringBroadbandEnergy is the normalized broadband energy around each string's harmonics.
	StringBroadbandEnergy []float64 `json:"string_broadband_energy"`
}

// TuningCalibrationEvent is emitted by the worklet during tuning calibration
// mode when a stable F0 is detected on a single open string.
type TuningCalibrationEvent struct {
	Event string  `json:"event"` // "calibration_f0"
	Hz    float64 `json:"hz"`
	Note  string  `json:"note"`
}

// TransitionStats holds per-pair chord transition timing metrics.
type TransitionStats struct {
	FromChord string  `json:"from_chord"`
	ToChord   string  `json:"to_chord"`
	LastMs    int64   `json:"last_ms"`
	BestMs    int64   `json:"best_ms"`
	AvgMs     float64 `json:"avg_ms"`
	Attempts  int     `json:"attempts"`
}

// AnchorFinger identifies a fretted position that stays planted across a chord transition.
type AnchorFinger struct {
	StringIndex int `json:"string_index"`
	Fret        int `json:"fret"`
}

// UIStateUpdate is sent Go→Browser via DataChannel to drive the fretboard UI.
type UIStateUpdate struct {
	Version int    `json:"version"`
	EventID string `json:"event_id"`
	Event   string `json:"event"` // "lesson_state_update"
	// SpeechActive mirrors the server VAD's open speech window. The client
	// forwards it to the AudioWorklet, which must not emit chord events while a
	// person is talking: a voice is not a strum.
	SpeechActive  bool   `json:"speech_active"`
	TargetChord   string `json:"target_chord"`
	TargetFrets   []int  `json:"target_frets,omitempty"`
	CurrentStreak int    `json:"current_streak"`
	FeedbackText  string `json:"feedback_text"`
	// StringStatus is a 6-element slice: "ok" | "muted" | "buzz" | "silent"
	// Index 0 = low E string, Index 5 = high e string.
	StringStatus          []string         `json:"string_status"`
	Transition            *TransitionStats `json:"transition,omitempty"`
	AnchorFingers         []AnchorFinger   `json:"anchor_fingers,omitempty"`
	ExperimentalPerString bool             `json:"experimental_per_string,omitempty"`

	// ── Added for the local practice API (v3) ─────────────────────────────
	// These make one update a complete, self-describing snapshot, so a client
	// can render the whole screen from it without holding its own copy of the
	// curriculum or the chord library.
	SessionID     string        `json:"session_id,omitempty"`
	Mode          string        `json:"mode,omitempty"` // "livekit" | "local"
	Step          *StepInfo     `json:"step,omitempty"`
	DetectedChord string        `json:"detected_chord,omitempty"`
	Confidence    float64       `json:"confidence,omitempty"`
	RunnerUpChord string        `json:"runner_up_chord,omitempty"`
	RunnerUpScore float64       `json:"runner_up_score,omitempty"`
	Chroma        []float64     `json:"chroma,omitempty"`
	Inversion     bool          `json:"inversion,omitempty"`
	BassNote      string        `json:"bass_note,omitempty"`
	Coach         *CoachLine    `json:"coach,omitempty"`
	Stats         *SessionStats `json:"stats,omitempty"`
	Latency       *LatencyStats `json:"latency,omitempty"`
	Tuning        *TuningInfo   `json:"tuning,omitempty"`
	Complete      bool          `json:"complete,omitempty"`
}

// CoachLine is one spoken coaching decision, with the policy's reasoning kept
// for the UI and for post-session review.
type CoachLine struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Stage int    `json:"stage"`
	Text  string `json:"text"`
	// Reason explains why the policy spoke (or why it stayed quiet) for this
	// strum. Shown in the UI's detail drawer, never spoken.
	Reason string `json:"reason,omitempty"`
	// AtMs is the worklet onset time of the strum that triggered the line.
	AtMs int64 `json:"at_ms"`
}

// StepInfo is the curriculum position, so the UI never has to guess it.
type StepInfo struct {
	ID            int    `json:"id"`
	Index         int    `json:"index"`
	Total         int    `json:"total"`
	Name          string `json:"name"`
	Exercise      string `json:"exercise"`
	TargetChord   string `json:"target_chord"`
	SecondChord   string `json:"second_chord,omitempty"`
	RepsToAdvance int    `json:"reps_to_advance"`
}

// SessionStats is the running score for the current session.
type SessionStats struct {
	Strums            int            `json:"strums"`
	Clean             int            `json:"clean"`
	Accuracy          float64        `json:"accuracy"`
	BestTransitionMs  int64          `json:"best_transition_ms"`
	LastTransitionMs  int64          `json:"last_transition_ms"`
	Mistakes          map[string]int `json:"mistakes,omitempty"`
	SecondsPracticing int            `json:"seconds_practicing"`
}

// LatencyStats reports how long the server took to turn a strum into a
// decision. End-to-end latency (audio capture to pixels) is measured on the
// client, which owns the audio clock.
type LatencyStats struct {
	LastDecisionMs float64 `json:"last_decision_ms"`
	P50DecisionMs  float64 `json:"p50_decision_ms"`
	P95DecisionMs  float64 `json:"p95_decision_ms"`
	Samples        int     `json:"samples"`
}

// TuningInfo is the measured tuning offset for the session.
type TuningInfo struct {
	OffsetCents float64 `json:"offset_cents"`
	Calibrated  bool    `json:"calibrated"`
}
