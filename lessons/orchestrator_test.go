package lessons

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Abhinav-Rao24/Zeplin/dsp"
	"github.com/Abhinav-Rao24/Zeplin/memory"
)

func TestChordLibrary(t *testing.T) {
	expectedChords := []string{
		"C_Major", "G_Major", "D_Major", "E_Minor",
		"A_Minor", "E_Major", "A_Major", "D_Minor",
	}

	for _, name := range expectedChords {
		def := ChordByName(name)
		if def == nil {
			t.Fatalf("Expected chord %q not found in library", name)
		}
		if len(def.PitchClasses) != 3 {
			t.Errorf("Expected 3 pitch classes for triad %q, got %d", name, len(def.PitchClasses))
		}
		if len(def.OpenStringFingering) != 6 {
			t.Errorf("Expected 6 strings in fingering for %q, got %d", name, len(def.OpenStringFingering))
		}
	}
}

func TestLessonSessionProgression(t *testing.T) {
	session := NewLessonSession("test-user", "Student")

	if session.CurrentStep.TargetChord != "E_Minor" {
		t.Fatalf("Expected initial target E_Minor, got %s", session.CurrentStep.TargetChord)
	}

	// Strum 3 clean times to advance
	streak := session.IncrStreak()
	if streak != 1 {
		t.Errorf("Expected streak 1, got %d", streak)
	}
	session.IncrStreak()
	streak = session.IncrStreak()
	if streak != 3 {
		t.Errorf("Expected streak 3, got %d", streak)
	}

	// Advance step
	advanced := session.AdvanceStep()
	if !advanced {
		t.Fatalf("Expected AdvanceStep to succeed")
	}

	if session.CurrentStep.TargetChord != "A_Minor" {
		t.Errorf("Expected step 2 to be A_Minor, got %s", session.CurrentStep.TargetChord)
	}
	if session.SuccessStreak != 0 {
		t.Errorf("Expected streak to reset on advance, got %d", session.SuccessStreak)
	}

	// Mistake resets streak
	session.IncrStreak()
	session.RecordMistake(MistakeWrongChord)
	session.ResetStreak()
	if session.SuccessStreak != 0 {
		t.Errorf("Expected streak 0 after reset, got %d", session.SuccessStreak)
	}
	if session.MistakeLog[MistakeWrongChord] != 1 {
		t.Errorf("Expected 1 mistake recorded, got %d", session.MistakeLog[MistakeWrongChord])
	}
}

func TestTransitionExercise(t *testing.T) {
	session := NewLessonSession("test-user", "Student")
	// Step 3 is Em -> Am transition
	session.setStep(2)

	if session.CurrentStep.Exercise != ExerciseTransition {
		t.Fatalf("Expected ExerciseTransition for step 3, got %s", session.CurrentStep.Exercise)
	}

	// Initially targeting first chord (Em)
	target1 := session.ActiveTarget()
	if target1 != "E_Minor" {
		t.Errorf("Expected first target E_Minor, got %s", target1)
	}

	// Flip transition
	session.FlipTransition()
	target2 := session.ActiveTarget()
	if target2 != "A_Minor" {
		t.Errorf("Expected flipped target A_Minor, got %s", target2)
	}
}

func TestTuningOffsetCalculation(t *testing.T) {
	const refE2 = 82.41

	// In tune
	offsetInTune := 1200 * math.Log2(refE2/refE2)
	if math.Abs(offsetInTune) > 0.001 {
		t.Errorf("Expected 0 offset for 82.41 Hz, got %f", offsetInTune)
	}

	// 10 cents flat: 82.41 * 2^(-10/1200) ≈ 81.93 Hz
	hzFlat := refE2 * math.Pow(2, -10.0/1200.0)
	offsetFlat := 1200 * math.Log2(hzFlat/refE2)
	if math.Abs(offsetFlat-(-10.0)) > 0.01 {
		t.Errorf("Expected -10 cents offset, got %f", offsetFlat)
	}
}

func TestSpeechGatingSuppressesChord(t *testing.T) {
	var published []dsp.UIStateUpdate
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		published = append(published, u)
	})

	sessionID := "student-1"
	sess := orch.GetOrCreateSession(sessionID)

	// Enable speech active
	orch.SetSpeechActive(sessionID, true)

	// Trigger chord event while speaking
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.95,
	})

	if sess.SuccessStreak != 0 {
		t.Errorf("Expected chord event to be suppressed while speech is active, but streak became %d", sess.SuccessStreak)
	}
	if len(published) != 0 {
		t.Errorf("Expected no published state update while speech active, got %d", len(published))
	}

	// Disable speech active
	orch.SetSpeechActive(sessionID, false)

	// Trigger chord event when listening
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.95,
	})

	if sess.SuccessStreak != 1 {
		t.Errorf("Expected streak to increment to 1 after speech inactive, got %d", sess.SuccessStreak)
	}
	if len(published) != 1 {
		t.Errorf("Expected 1 published state update, got %d", len(published))
	}
}

func TestStartSession(t *testing.T) {
	var published []dsp.UIStateUpdate
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		published = append(published, u)
	})

	orch.StartSession("student-2")

	if len(published) != 1 {
		t.Fatalf("Expected 1 UI state update from StartSession, got %d", len(published))
	}

	u := published[0]
	if u.TargetChord != "E_Minor" {
		t.Errorf("Expected initial target E_Minor, got %s", u.TargetChord)
	}
	// E minor has all 6 strings played (no muted strings)
	for i, s := range u.StringStatus {
		if s != "ok" {
			t.Errorf("Expected string %d to be ok for E_Minor, got %s", i, s)
		}
	}
}

type mockStore struct {
	savedStep   int
	savedStreak int
	mistakes    []string
	savedRecord bool
}

func (m *mockStore) SaveCurriculumProgress(studentID string, stepID, streak int, completedSteps []int) error {
	m.savedStep = stepID
	m.savedStreak = streak
	return nil
}

func (m *mockStore) GetCurriculumProgress(studentID string) (int, int, []int, error) {
	return 2, 1, []int{1}, nil // step 2 = A_Minor
}

func (m *mockStore) RecordMistake(studentID, chordName, mistakeType, details string) error {
	m.mistakes = append(m.mistakes, chordName+":"+mistakeType)
	return nil
}

func (m *mockStore) SaveSession(rec memory.SessionRecord) error {
	m.savedRecord = true
	return nil
}

func (m *mockStore) SaveChordProgress(studentID, chordID string, currentStreak, bestStreak, totalStrums, cleanStrums int) error {
	return nil
}

func (m *mockStore) GetChordProgress(studentID, chordID string) (int, int, int, int, error) {
	return 0, 0, 0, 0, nil
}

func (m *mockStore) SaveTransitionTiming(studentID, fromChord, toChord string, durationMs int64) (int64, float64, int, error) {
	return durationMs, float64(durationMs), 1, nil
}

func (m *mockStore) GetTransitionTiming(studentID, fromChord, toChord string) (int64, float64, int, error) {
	return 0, 0, 0, nil
}

func TestOrchestratorWithSQLiteStore(t *testing.T) {
	store := &mockStore{}
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {})
	orch.SetStore(store)

	// Resuming session should restore step 2 (A_Minor)
	sess := orch.GetOrCreateSession("student-3")
	if sess.CurrentStep.TargetChord != "A_Minor" {
		t.Errorf("Expected restored target A_Minor, got %s", sess.CurrentStep.TargetChord)
	}
	if sess.SuccessStreak != 1 {
		t.Errorf("Expected restored streak 1, got %d", sess.SuccessStreak)
	}

	// Mistake records into store
	orch.HandleChordEvent("student-3", dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "G_Major", // Wrong chord
		Confidence:    0.9,
	})
	if len(store.mistakes) != 1 {
		t.Errorf("Expected 1 mistake recorded in store, got %d", len(store.mistakes))
	}

	// Close session saves record
	orch.CloseSession("student-3")
	if !store.savedRecord {
		t.Errorf("Expected session record to be saved on CloseSession")
	}
}

func TestStrumBargeInAndAcousticGuard(t *testing.T) {
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {})
	var interruptedSession string
	orch.SetInterruptHandler(func(sessionID string) {
		interruptedSession = sessionID
	})

	// Case 1: Low-energy speaker bleed transient (< -28 dBFS) -> must NOT trigger barge-in
	interruptedSession = ""
	orch.HandleChordEvent("student-barge-in", dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "G_Major",
		Confidence:    0.85,
		RmsDBFS:       -34.0, // Speaker bleed level
	})
	if interruptedSession != "" {
		t.Errorf("Expected speaker bleed transient (-34 dBFS) to be suppressed from barge-in, but got %q", interruptedSession)
	}

	// Case 2: Genuine physical strum (>= -28 dBFS, confidence >= 0.70) -> MUST trigger barge-in
	interruptedSession = ""
	orch.HandleChordEvent("student-barge-in", dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "G_Major",
		Confidence:    0.92,
		RmsDBFS:       -18.5, // Physical guitar pick attack level
	})
	if interruptedSession != "student-barge-in" {
		t.Errorf("Expected genuine strum to trigger barge-in for student-barge-in, got %q", interruptedSession)
	}
}

func TestStrumTelemetryWindowAndMutedDetection(t *testing.T) {
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {})
	orch.SetPerStringDiagnostics(true)
	sessionID := "student-telemetry"
	sess := orch.GetOrCreateSession(sessionID)

	// Step 1: Default target is E_Minor
	// Strum 1: Clean E_Minor
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.95,
		BassNote:      "E2",
	})

	// Strum 2: Low confidence E_Minor (triggers muted B string index 4 detection)
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:               dsp.ChordEventVersion,
		DetectedChord:         "E_Minor",
		Confidence:            0.84,
		BassNote:              "E2",
		StringBandEnergy:      []float64{0.18, 0.16, 0.15, 0.14, 0.004, 0.13},
		StringBuzzRatio:       []float64{0.60, 0.58, 0.57, 0.55, 0.35, 0.51},
		StringBroadbandEnergy: []float64{0.22, 0.20, 0.20, 0.19, 0.02, 0.17},
	})

	// Strum 3: Wrong chord (sounded like G_Major)
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "G_Major",
		Confidence:    0.88,
		BassNote:      "G2",
	})

	// Strum 4: Clean E_Minor
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.91,
		BassNote:      "E2",
	})

	// Strum 5: Inversion (wrong bass A2)
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.85,
		Inversion:     true,
		BassNote:      "A2",
	})

	if len(sess.RecentStrums) != 5 {
		t.Fatalf("Expected 5 strums in rolling window, got %d", len(sess.RecentStrums))
	}

	// Strum 6: Another clean E_Minor -> rolling window should remain capped at 5
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.96,
		BassNote:      "E2",
	})

	if len(sess.RecentStrums) != 5 {
		t.Fatalf("Expected rolling window to cap at 5, got %d", len(sess.RecentStrums))
	}

	summary := sess.FormatRecentTelemetry()
	if summary == "" {
		t.Fatalf("Expected non-empty telemetry summary")
	}

	// Verify the summary contains the telemetry details
	if !containsStr(summary, "Muted string(s): B") && !containsStr(summary, "Wrong chord") {
		t.Errorf("Telemetry summary missing expected mistake context:\n%s", summary)
	}
}

func containsStr(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && (func() bool {
		for i := 0; i+len(substr) <= len(s); i++ {
			if s[i:i+len(substr)] == substr {
				return true
			}
		}
		return false
	})())
}

// TestMutedStringPhysicalDiagnosis verifies Validation Protocol V4:
// When a string is muted or buzzing during an otherwise correct shape,
// the DSP registers it, updates the fretboard with a muted indicator on that string,
// and gives an explicit physical instruction.
func TestMutedStringPhysicalDiagnosis(t *testing.T) {
	var lastUpdate dsp.UIStateUpdate
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		lastUpdate = u
	})
	orch.SetPerStringDiagnostics(true)

	sessionID := "student-muted-test"
	sess := orch.GetOrCreateSession(sessionID)
	orch.SetTargetChordQuiet(sessionID, "G_Major")

	// Strum G Major with muted B string (confidence 0.74 < 0.78 threshold)
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:               dsp.ChordEventVersion,
		DetectedChord:         "G_Major",
		Confidence:            0.81,
		BassNote:              "G2",
		StringBandEnergy:      []float64{0.19, 0.15, 0.15, 0.14, 0.004, 0.12},
		StringBuzzRatio:       []float64{0.60, 0.57, 0.56, 0.54, 0.33, 0.50},
		StringBroadbandEnergy: []float64{0.23, 0.20, 0.20, 0.18, 0.02, 0.16},
	})

	if sess.MistakeLog[MistakeMutedString] != 1 {
		t.Fatalf("Expected 1 muted string mistake recorded, got %d", sess.MistakeLog[MistakeMutedString])
	}

	// Verify UI state has 'muted' on index 4 (B string)
	if len(lastUpdate.StringStatus) != 6 {
		t.Fatalf("Expected 6 strings in StringStatus, got %d", len(lastUpdate.StringStatus))
	}
	if lastUpdate.StringStatus[4] != "muted" {
		t.Errorf("Expected StringStatus[4] (B string) to be 'muted', got %q", lastUpdate.StringStatus[4])
	}

	// Verify explicit physical feedback
	expectedMsg := "The B string is dropping out. Let it ring as loud as its neighbours."
	if lastUpdate.FeedbackText != expectedMsg {
		t.Errorf("Expected feedback %q, got %q", expectedMsg, lastUpdate.FeedbackText)
	}
}

// TestChordProgressionAndMultimodalSync verifies Validation Protocol V5:
// Completing the target repetitions smoothly advances to the next chord,
// updating UI state simultaneously without requiring a page reload.
func TestChordProgressionAndMultimodalSync(t *testing.T) {
	var updates []dsp.UIStateUpdate
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		updates = append(updates, u)
	})

	sessionID := "student-progression"
	sess := orch.GetOrCreateSession(sessionID)

	// Step 1: E_Minor requires 3 reps
	if sess.CurrentStep.TargetChord != "E_Minor" {
		t.Fatalf("Initial target chord should be E_Minor, got %s", sess.CurrentStep.TargetChord)
	}

	for i := 0; i < 3; i++ {
		orch.HandleChordEvent(sessionID, dsp.ChordEvent{
			Version:       dsp.ChordEventVersion,
			DetectedChord: "E_Minor",
			Confidence:    0.95,
			BassNote:      "E2",
		})
	}

	// Should advance to step 2: A_Minor
	if sess.CurrentStep.TargetChord != "A_Minor" {
		t.Errorf("Expected target chord to advance to A_Minor, got %s", sess.CurrentStep.TargetChord)
	}
	if sess.SuccessStreak != 0 {
		t.Errorf("Expected streak to reset to 0 upon step advance, got %d", sess.SuccessStreak)
	}

	// Verify that the final update emitted announces the next chord
	if len(updates) == 0 {
		t.Fatalf("Expected UI state updates during chord progression")
	}
	last := updates[len(updates)-1]
	if last.TargetChord != "A_Minor" {
		t.Errorf("Expected last UI update TargetChord to be A_Minor, got %s", last.TargetChord)
	}
}

// TestCumulativePracticeSummaryAndRetrospective verifies practice analytics
// tracking accuracy and formatting detailed statistics for student queries.
func TestCumulativePracticeSummaryAndRetrospective(t *testing.T) {
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {})
	sessionID := "student-summary-test"
	sess := orch.GetOrCreateSession(sessionID)

	// 1. Strum 3 clean times on E_Minor (advances to A_Minor)
	for i := 0; i < 3; i++ {
		orch.HandleChordEvent(sessionID, dsp.ChordEvent{
			Version:       dsp.ChordEventVersion,
			DetectedChord: "E_Minor",
			Confidence:    0.94,
			BassNote:      "E2",
		})
	}
	// 2. Strum 3 clean times on A_Minor (advances to Step 3: Em -> Am transition)
	for i := 0; i < 3; i++ {
		orch.HandleChordEvent(sessionID, dsp.ChordEvent{
			Version:       dsp.ChordEventVersion,
			DetectedChord: "A_Minor",
			Confidence:    0.94,
			BassNote:      "A2",
		})
	}
	// 3. Strum 1 clean time on first half of transition (E_Minor)
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.94,
		BassNote:      "E2",
	})
	// Total clean so far: 7. Now simulate 2 muted strums and 1 wrong chord
	for i := 0; i < 2; i++ {
		orch.HandleChordEvent(sessionID, dsp.ChordEvent{
			Version:       dsp.ChordEventVersion,
			DetectedChord: "A_Minor",
			Confidence:    0.73, // Muted string issue
			BassNote:      "A2",
		})
	}
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "G_Major", // Wrong chord
		Confidence:    0.89,
		BassNote:      "G2",
	})

	if sess.TotalStrums != 10 {
		t.Fatalf("Expected 10 total strums, got %d", sess.TotalStrums)
	}
	if sess.TotalCorrect != 7 {
		t.Fatalf("Expected 7 correct strums, got %d", sess.TotalCorrect)
	}

	summary := sess.FormatPracticeSummary()
	if !containsStr(summary, "Total Strums: 10") {
		t.Errorf("Summary missing total strums: %s", summary)
	}
	if !containsStr(summary, "Clean Strums: 7") {
		t.Errorf("Summary missing clean strums: %s", summary)
	}
	if !containsStr(summary, "70% accuracy") {
		t.Errorf("Summary missing accuracy calculation: %s", summary)
	}
}

func TestAdvanceChordAndIntentOrder(t *testing.T) {
	// 1. Verify isAdvanceIntent triggers
	if !isAdvanceIntent("next chord") {
		t.Errorf("Expected 'next chord' to be advance intent")
	}
	if !isAdvanceIntent("let's move on") {
		t.Errorf("Expected 'let\\'s move on' to be advance intent")
	}
	if !isAdvanceIntent("skip this") {
		t.Errorf("Expected 'skip this' to be advance intent")
	}
	// Verify tight triggers do NOT fire on questions with bare words
	if isAdvanceIntent("should I continue strumming?") {
		t.Errorf("Did not expect 'should I continue strumming?' to trigger advance intent")
	}
	if isAdvanceIntent("can I advance my fingers?") {
		t.Errorf("Did not expect 'can I advance my fingers?' to trigger advance intent")
	}

	// 2. Verify AdvanceChord advances curriculum and restores progress
	var published []dsp.UIStateUpdate
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		published = append(published, u)
	})
	sessionID := "student-advance-test"
	sess := orch.GetOrCreateSession(sessionID)
	if sess.CurrentStep.TargetChord != "E_Minor" {
		t.Fatalf("Expected initial step E_Minor, got %s", sess.CurrentStep.TargetChord)
	}

	orch.AdvanceChord(sessionID)
	if sess.CurrentStep.TargetChord != "A_Minor" {
		t.Fatalf("Expected advanced step A_Minor, got %s", sess.CurrentStep.TargetChord)
	}
	if len(published) == 0 {
		t.Fatalf("Expected published UI update on advance")
	}
	lastUpdate := published[len(published)-1]
	if lastUpdate.TargetChord != "A_Minor" {
		t.Errorf("Expected published target A_Minor, got %s", lastUpdate.TargetChord)
	}

	// 3. Verify Check Order in HandleSpeech:
	// "let's move on to G major" contains both advance trigger ("move on") and chord ("g major").
	// extractRequestedChord MUST take precedence over isAdvanceIntent.
	speech := "let's move on to G major"
	reqChord := extractRequestedChord(speech)
	if reqChord != "G_Major" {
		t.Fatalf("Expected extractRequestedChord to detect G_Major, got %s", reqChord)
	}
}

func TestChordTransitionTimingSyntheticStream(t *testing.T) {
	tmpDir := t.TempDir()
	store, err := memory.NewSQLiteStore(tmpDir + "/transition_test.db")
	if err != nil {
		t.Fatalf("Failed to create SQLiteStore: %v", err)
	}
	defer store.Close()

	var updates []dsp.UIStateUpdate
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		updates = append(updates, u)
	})
	orch.SetStore(store)

	sessionID := "student-transition-timing"
	sess := orch.GetOrCreateSession(sessionID)
	// Step 3 (index 2): Em -> Am transition, RepsToAdvance = 4
	sess.setStep(2)

	// 4 clean E_Minor strums at t=1000, 1500, 2000, 2500 -> flips to A_Minor
	for _, ts := range []int64{1000, 1500, 2000, 2500} {
		orch.HandleChordEvent(sessionID, dsp.ChordEvent{
			Version:       dsp.ChordEventVersion,
			DetectedChord: "E_Minor",
			Confidence:    0.95,
			BassNote:      "E2",
			TimestampMs:   ts,
		})
	}
	if sess.ActiveTarget() != "A_Minor" {
		t.Fatalf("Expected target A_Minor after 4 clean Em strums, got %s", sess.ActiveTarget())
	}

	// Switch 1: E_Minor (2500) -> A_Minor (3900) => gap = 1400ms -> flips to E_Minor
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "A_Minor",
		Confidence:    0.94,
		BassNote:      "A2",
		TimestampMs:   3900,
	})
	last := updates[len(updates)-1]
	if last.Transition == nil {
		t.Fatalf("Expected Transition stats on UIStateUpdate")
	}
	if last.Transition.FromChord != "E_Minor" || last.Transition.ToChord != "A_Minor" {
		t.Errorf("Expected Em->Am, got %s->%s", last.Transition.FromChord, last.Transition.ToChord)
	}
	if last.Transition.LastMs != 1400 || last.Transition.BestMs != 1400 || last.Transition.AvgMs != 1400 || last.Transition.Attempts != 1 {
		t.Errorf("Unexpected first Em->Am stats: %+v", last.Transition)
	}

	// Switch 2: A_Minor (3900) -> E_Minor (4700) => gap = 800ms -> flips to A_Minor
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.95,
		BassNote:      "E2",
		TimestampMs:   4700,
	})
	last = updates[len(updates)-1]
	if last.Transition == nil || last.Transition.FromChord != "A_Minor" || last.Transition.ToChord != "E_Minor" {
		t.Fatalf("Expected Am->Em transition, got %+v", last.Transition)
	}
	if last.Transition.LastMs != 800 || last.Transition.BestMs != 800 || last.Transition.Attempts != 1 {
		t.Errorf("Unexpected Am->Em stats: %+v", last.Transition)
	}

	// Switch 3: E_Minor (4700) -> A_Minor (5700) => gap = 1000ms (new best for Em->Am, avg = (1400+1000)/2 = 1200)
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "A_Minor",
		Confidence:    0.94,
		BassNote:      "A2",
		TimestampMs:   5700,
	})
	last = updates[len(updates)-1]
	if last.Transition == nil {
		t.Fatalf("Expected Transition stats on UIStateUpdate")
	}
	if last.Transition.LastMs != 1000 || last.Transition.BestMs != 1000 || last.Transition.AvgMs != 1200 || last.Transition.Attempts != 2 {
		t.Errorf("Unexpected second Em->Am stats: %+v", last.Transition)
	}

	// Verify SQLite persistence matches
	best, avg, attempts, err := store.GetTransitionTiming(sessionID, "E_Minor", "A_Minor")
	if err != nil {
		t.Fatalf("GetTransitionTiming error: %v", err)
	}
	if best != 1000 || avg != 1200 || attempts != 2 {
		t.Errorf("SQLite mismatch: best=%d avg=%f attempts=%d", best, avg, attempts)
	}
}

func TestStrumRegularityRegularAndIrregular(t *testing.T) {
	var updates []dsp.UIStateUpdate
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		updates = append(updates, u)
	})

	// 1. Regular stream on C_Major (Step 5, index 4, RepsToAdvance = 5)
	// Intervals: 500, 510, 490, 500 ms -> mean = 500ms, CV ~ 0.014 (well below 0.25)
	regSession := "student-regular-rhythm"
	regSess := orch.GetOrCreateSession(regSession)
	regSess.setStep(4) // C_Major, RepsToAdvance = 5

	for _, ts := range []int64{1000, 1500, 2010, 2500} {
		orch.HandleChordEvent(regSession, dsp.ChordEvent{
			Version:       dsp.ChordEventVersion,
			DetectedChord: "C_Major",
			Confidence:    0.95,
			BassNote:      "C3",
			TimestampMs:   ts,
		})
	}
	if regSess.LastStrumMeanMs != 500 {
		t.Errorf("Expected mean 500ms for regular stream, got %.2f", regSess.LastStrumMeanMs)
	}
	if regSess.LastStrumCV >= 0.05 {
		t.Errorf("Expected low CV (<0.05) for regular stream, got %.4f", regSess.LastStrumCV)
	}
	if regSess.StrumRhythmCoached {
		t.Errorf("Expected no rhythm coaching on a regular run")
	}
	for _, u := range updates {
		if containsStr(u.FeedbackText, "steady") {
			t.Errorf("Did not expect rhythm coaching feedback on regular run, got %q", u.FeedbackText)
		}
	}

	// 2. Irregular stream on C_Major
	// Intervals: 300ms, 1200ms, 350ms -> clearly uneven (CV > 0.5)
	updates = nil
	irregSession := "student-irregular-rhythm"
	irregSess := orch.GetOrCreateSession(irregSession)
	irregSess.setStep(4) // C_Major, RepsToAdvance = 5

	// First 2 strums: not enough intervals yet -> no coaching
	for _, ts := range []int64{1000, 1300} {
		orch.HandleChordEvent(irregSession, dsp.ChordEvent{
			Version:       dsp.ChordEventVersion,
			DetectedChord: "C_Major",
			Confidence:    0.95,
			BassNote:      "C3",
			TimestampMs:   ts,
		})
	}
	if irregSess.StrumRhythmCoached {
		t.Errorf("Should not coach rhythm before 3 strums")
	}

	// 3rd strum at +1200ms (ts=2500): intervals [300, 1200], mean=750, stddev=450, CV=0.60 >= 0.25 -> coaches once!
	orch.HandleChordEvent(irregSession, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "C_Major",
		Confidence:    0.95,
		BassNote:      "C3",
		TimestampMs:   2500,
	})
	if irregSess.LastStrumMeanMs != 750 {
		t.Errorf("Expected mean 750ms, got %.2f", irregSess.LastStrumMeanMs)
	}
	if math.Abs(irregSess.LastStrumCV-0.60) > 0.01 {
		t.Errorf("Expected CV ~0.60, got %.4f", irregSess.LastStrumCV)
	}
	if !irregSess.StrumRhythmCoached {
		t.Errorf("Expected StrumRhythmCoached to be true after 3 uneven strums")
	}
	last := updates[len(updates)-1]
	if !containsStr(last.FeedbackText, "steady") {
		t.Errorf("Expected rhythm coaching feedback on uneven run, got %q", last.FeedbackText)
	}
}

func TestAnchorFingerCuesAndCurriculumPairs(t *testing.T) {
	// 1. Verify DeriveAnchorFrets derives directly from OpenStringFingering for every curriculum transition pair
	for _, step := range V1Curriculum {
		if step.Exercise != ExerciseTransition {
			continue
		}
		anchors := DeriveAnchorFrets(step.TargetChord, step.SecondChord)
		if step.TargetChord == "E_Minor" && step.SecondChord == "A_Minor" {
			if len(anchors) != 1 || anchors[0].StringIndex != 2 || anchors[0].Fret != 2 {
				t.Errorf("Expected Em->Am anchor at D string (index 2) fret 2, got %+v", anchors)
			}
			cue := FormatAnchorCue(step.TargetChord, step.SecondChord)
			if !containsStr(cue, "D string, fret 2") {
				t.Errorf("Expected anchor cue mentioning D string, fret 2, got %q", cue)
			}
		}
		if step.TargetChord == "G_Major" && step.SecondChord == "C_Major" {
			if len(anchors) != 0 {
				t.Errorf("Expected no shared fretted anchors for G_Major->C_Major, got %+v", anchors)
			}
		}
	}

	// 2. Verify UIStateUpdate includes AnchorFingers and one-line cue is spoken once when transition step appears
	var updates []dsp.UIStateUpdate
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		updates = append(updates, u)
	})
	sessionID := "student-anchor-test"
	sess := orch.GetOrCreateSession(sessionID)

	// Start on Step 2 (A_Minor, index 1, RepsToAdvance = 3)
	sess.setStep(1)
	for _, ts := range []int64{1000, 1500, 2000} {
		orch.HandleChordEvent(sessionID, dsp.ChordEvent{
			Version:       dsp.ChordEventVersion,
			DetectedChord: "A_Minor",
			Confidence:    0.95,
			BassNote:      "A2",
			TimestampMs:   ts,
		})
	}

	// Should now have advanced to Step 3 (Em -> Am transition)
	if sess.CurrentStep.Exercise != ExerciseTransition {
		t.Fatalf("Expected transition step after completing A_Minor, got %s", sess.CurrentStep.Exercise)
	}
	if !sess.AnchorCueSpoken {
		t.Errorf("Expected AnchorCueSpoken to be true on entering transition step")
	}
	if len(updates) == 0 {
		t.Fatalf("Expected UI updates")
	}
	last := updates[len(updates)-1]
	if !containsStr(last.FeedbackText, "D string, fret 2") {
		t.Errorf("Expected first transition announcement to include anchor cue, got %q", last.FeedbackText)
	}
	if len(last.AnchorFingers) != 1 || last.AnchorFingers[0].StringIndex != 2 || last.AnchorFingers[0].Fret != 2 {
		t.Errorf("Expected UIStateUpdate.AnchorFingers to contain D string fret 2, got %+v", last.AnchorFingers)
	}
}

type blockingBrainRunner struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingBrainRunner) ProcessTurn(ctx context.Context, sessionID string, text string) error {
	select {
	case b.started <- struct{}{}:
	default:
	}
	select {
	case <-b.release:
	case <-time.After(5 * time.Second):
	}
	return nil
}

func TestFastPathUnblockedBy5sSlowLLM(t *testing.T) {
	var mu sync.Mutex
	var updates []dsp.UIStateUpdate

	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		mu.Lock()
		updates = append(updates, u)
		mu.Unlock()
	})
	defer orch.Close()

	blocker := &blockingBrainRunner{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	defer close(blocker.release)

	orch.SetBrainRunner(blocker)
	orch.SetLLMTimeout(150 * time.Millisecond)

	sessionID := "student-fast-slow"

	// 1. Trigger slow LLM path and wait until it is actively blocked for 5s
	go orch.HandleSpeech(context.Background(), sessionID, "What is a fretboard?")
	select {
	case <-blocker.started:
	case <-time.After(1 * time.Second):
		t.Fatalf("Slow LLM path did not start within 1s")
	}

	// 2. Immediately send chord event on fast path and assert it completes promptly
	start := time.Now()
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "G_Major",
		Confidence:    0.91,
		BassNote:      "G2",
		TimestampMs:   1000,
	})
	elapsed := time.Since(start)

	if elapsed > 100*time.Millisecond {
		t.Fatalf("Fast path chord feedback took too long while LLM blocked: %v", elapsed)
	}

	mu.Lock()
	count := len(updates)
	var lastFb string
	if count > 0 {
		lastFb = updates[count-1].FeedbackText
	}
	mu.Unlock()

	// The feedback policy names the chord to aim for (the session target), not
	// the chord that was heard, so the line coaches the fix rather than the error.
	if count == 0 || !containsStr(lastFb, "E minor") {
		t.Fatalf("Expected immediate chord feedback on UIStateUpdate, got count=%d lastFb=%q", count, lastFb)
	}

	// 3. Wait past the 150ms LLM timeout and verify the stale 5s LLM call is dropped
	time.Sleep(250 * time.Millisecond)
	if dropped := orch.DroppedLateReplies(); dropped != 1 {
		t.Errorf("Expected 1 dropped late LLM reply, got %d", dropped)
	}
}

type blockingTTSRunner struct {
	started chan struct{}
	release chan struct{}
	mu      sync.Mutex
	spoken  []string
}

func (t *blockingTTSRunner) Speak(text string) error {
	t.mu.Lock()
	isFirst := len(t.spoken) == 0
	t.spoken = append(t.spoken, text)
	t.mu.Unlock()

	if isFirst {
		select {
		case t.started <- struct{}{}:
		default:
		}
		<-t.release
	}
	return nil
}

func TestBoundedTTSQueueDropsStaleLines(t *testing.T) {
	orch := NewOrchestrator(nil, nil, nil)
	defer orch.Close()

	ttsMock := &blockingTTSRunner{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	orch.SetTTSRunner(ttsMock)

	// First line blocks inside ttsLoop
	orch.speak("line-0")
	select {
	case <-ttsMock.started:
	case <-time.After(1 * time.Second):
		t.Fatalf("ttsLoop did not start speaking line-0")
	}

	// Push 5 newer lines while TTS is blocked; cap=1 so each newer line replaces the queued one
	for i := 1; i <= 5; i++ {
		orch.speak("line-" + string(rune('0'+i)))
	}

	if depth := orch.TTSQueueDepth(); depth != 1 {
		t.Fatalf("expected TTS queue depth 1, got %d", depth)
	}
	if dropped := orch.TTSDropped(); dropped != 4 {
		t.Fatalf("expected 4 dropped stale TTS lines, got %d", dropped)
	}

	close(ttsMock.release)
	time.Sleep(50 * time.Millisecond)

	ttsMock.mu.Lock()
	defer ttsMock.mu.Unlock()
	if len(ttsMock.spoken) != 2 || ttsMock.spoken[0] != "line-0" || ttsMock.spoken[1] != "line-5" {
		t.Fatalf("expected [line-0, line-5], got %v", ttsMock.spoken)
	}
}

type failingTTSRunner struct{}

func (f *failingTTSRunner) Speak(text string) error {
	return errors.New("simulated TTS network failure")
}

type failingBrainRunner struct{}

func (f *failingBrainRunner) ProcessTurn(ctx context.Context, sessionID string, text string) error {
	return errors.New("simulated Groq network failure")
}

func TestDegradeWhenTTSAlwaysFailsAndLLMAlwaysFails(t *testing.T) {
	var mu sync.Mutex
	var updates []dsp.UIStateUpdate

	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		mu.Lock()
		updates = append(updates, u)
		mu.Unlock()
	})
	defer orch.Close()

	orch.SetTTSRunner(&failingTTSRunner{})
	orch.SetBrainRunner(&failingBrainRunner{})

	sessionID := "student-degraded"

	// 1. Trigger TTS coaching line ("Good. Hold it steady.") -> TTS fails -> must appear in UI state
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.95,
		BassNote:      "E2",
		TimestampMs:   1000,
	})

	// Wait briefly for ttsLoop to attempt Speak and publish fallback UI state
	deadline := time.Now().Add(500 * time.Millisecond)
	var sawTTSFallback bool
	for time.Now().Before(deadline) {
		mu.Lock()
		for _, u := range updates {
			if containsStr(u.FeedbackText, "Hold it steady") {
				sawTTSFallback = true
				break
			}
		}
		mu.Unlock()
		if sawTTSFallback {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sawTTSFallback {
		t.Fatalf("expected TTS fallback coaching line to be published as UI state")
	}

	// 2. Trigger LLM turn -> LLM fails -> canned fallback line must be published
	orch.HandleSpeech(context.Background(), sessionID, "What is a fretboard?")

	mu.Lock()
	var sawLLMFallback bool
	for _, u := range updates {
		if containsStr(u.FeedbackText, "keep strumming") {
			sawLLMFallback = true
			break
		}
	}
	mu.Unlock()
	if !sawLLMFallback {
		t.Fatalf("expected canned LLM fallback line to be published as UI state")
	}

	// 3. Session must still be alive and evaluate subsequent chords without panicking
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.95,
		BassNote:      "E2",
		TimestampMs:   2000,
	})
	sess := orch.GetOrCreateSession(sessionID)
	if sess.SuccessStreak != 2 {
		t.Errorf("expected session to remain alive with streak 2, got %d", sess.SuccessStreak)
	}
}

func loadFixtureEvents(t *testing.T, path string) []dsp.ChordEvent {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read fixture %s: %v", path, err)
	}
	var events []dsp.ChordEvent
	if err := json.Unmarshal(raw, &events); err != nil {
		t.Fatalf("failed to unmarshal fixture %s: %v", path, err)
	}
	return events
}

func TestPerStringFixturesCleanMutedBuzz(t *testing.T) {
	clean := loadFixtureEvents(t, "testdata/clean_strums.json")
	muted := loadFixtureEvents(t, "testdata/muted_strums.json")
	buzzing := loadFixtureEvents(t, "testdata/buzzing_strums.json")

	if len(clean) != 10 || len(muted) != 10 || len(buzzing) != 10 {
		t.Fatalf("expected 10 fixtures each, got clean=%d muted=%d buzzing=%d", len(clean), len(muted), len(buzzing))
	}

	// 1. Clean strums: zero muted or buzzing flags
	for _, evt := range clean {
		def := ChordByName(evt.DetectedChord)
		m, b := diagnoseStrings(evt, def)
		if len(m) != 0 || len(b) != 0 {
			t.Errorf("clean fixture %s (%s) falsely flagged muted=%v buzz=%v", evt.EventID, evt.DetectedChord, m, b)
		}
	}

	// 2. Muted strums: exactly 1 muted flag, 0 buzz flags
	for _, evt := range muted {
		def := ChordByName(evt.DetectedChord)
		m, b := diagnoseStrings(evt, def)
		if len(m) != 1 || len(b) != 0 {
			t.Errorf("muted fixture %s (%s) expected 1 muted & 0 buzz, got muted=%v buzz=%v", evt.EventID, evt.DetectedChord, m, b)
		}
	}

	// 3. Buzzing strums: 0 muted flags, exactly 1 buzz flag
	for _, evt := range buzzing {
		def := ChordByName(evt.DetectedChord)
		m, b := diagnoseStrings(evt, def)
		if len(m) != 0 || len(b) != 1 {
			t.Errorf("buzz fixture %s (%s) expected 0 muted & 1 buzz, got muted=%v buzz=%v", evt.EventID, evt.DetectedChord, m, b)
		}
	}

	// 4. Weak evidence: emit NO flags
	weak := clean[0]
	weak.Confidence = 0.45
	weak.StringBandEnergy = []float64{0.001, 0.001, 0.001, 0.001, 0.001, 0.001}
	m, b := diagnoseStrings(weak, ChordByName("E_Minor"))
	if len(m) != 0 || len(b) != 0 {
		t.Errorf("weak evidence should emit no flags, got muted=%v buzz=%v", m, b)
	}
}

func TestRejectsOldChordEventVersionAndGuardsTransitionGap(t *testing.T) {
	var updates []dsp.UIStateUpdate
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		updates = append(updates, u)
	})
	defer orch.Close()

	sessionID := "student-version-guard"
	sess := orch.GetOrCreateSession(sessionID)

	// Old tab sending version 0 / version 1 without per-string fields must be rejected
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       1,
		DetectedChord: "E_Minor",
		Confidence:    0.95,
	})
	if len(updates) != 0 || sess.TotalStrums != 0 || sess.MistakeLog[MistakeMutedString] != 0 {
		t.Fatalf("expected v1 event to be rejected completely, got updates=%d strums=%d", len(updates), sess.TotalStrums)
	}

	// Transition gap guards + StartSession clock reset
	sess.setStep(2) // Em -> Am transition
	for _, ts := range []int64{1000, 1500, 2000, 2500} {
		orch.HandleChordEvent(sessionID, dsp.ChordEvent{
			Version:       dsp.ChordEventVersion,
			DetectedChord: "E_Minor",
			Confidence:    0.95,
			OnsetMs:       ts,
		})
	}
	// Simulate reconnect: StartSession resets audio-clock timestamps so a restarted clock (onset=500 < 2500)
	// does NOT produce a negative gap, and a >30s gap is dropped.
	orch.StartSession(sessionID)
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "A_Minor",
		Confidence:    0.95,
		OnsetMs:       500,
	})
	if sess.LastTransition != nil {
		t.Errorf("expected no transition recorded after StartSession clock reset, got %+v", sess.LastTransition)
	}
}

type recordingTTSRunner struct {
	mu     sync.Mutex
	spoken []string
}

func (r *recordingTTSRunner) Speak(text string) error {
	r.mu.Lock()
	r.spoken = append(r.spoken, text)
	r.mu.Unlock()
	return nil
}

func TestAttemptCoachingGuards(t *testing.T) {
	orch := NewOrchestrator(nil, nil, nil)
	defer orch.Close()
	orch.SetPerStringDiagnostics(true)
	rec := &recordingTTSRunner{}
	orch.SetTTSRunner(rec)

	sessionID := "student-coaching-guard"
	// Send 3 identical muted-B strums in one attempt -> should only speak ONCE
	for i := 0; i < 3; i++ {
		orch.HandleChordEvent(sessionID, dsp.ChordEvent{
			Version:               dsp.ChordEventVersion,
			DetectedChord:         "E_Minor",
			Confidence:            0.84,
			BassNote:              "E2",
			OnsetMs:               int64(1000 + i*500),
			StringBandEnergy:      []float64{0.18, 0.16, 0.15, 0.14, 0.004, 0.13},
			StringBuzzRatio:       []float64{0.60, 0.58, 0.57, 0.55, 0.35, 0.51},
			StringBroadbandEnergy: []float64{0.22, 0.20, 0.20, 0.19, 0.02, 0.17},
		})
	}
	time.Sleep(50 * time.Millisecond)

	rec.mu.Lock()
	count := len(rec.spoken)
	rec.mu.Unlock()
	if count != 1 {
		t.Fatalf("expected muted coaching to speak once per attempt, spoke %d times", count)
	}
}

func TestDroppedTTSPublishesToUI(t *testing.T) {
	var mu sync.Mutex
	var updates []dsp.UIStateUpdate

	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		mu.Lock()
		updates = append(updates, u)
		mu.Unlock()
	})
	defer orch.Close()

	ttsMock := &blockingTTSRunner{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	orch.SetTTSRunner(ttsMock)

	// Block ttsLoop on line-0
	orch.speakFor("student-tts-drop", "line-0")
	select {
	case <-ttsMock.started:
	case <-time.After(1 * time.Second):
		t.Fatalf("ttsLoop did not start")
	}

	// Queue line-1, then replace it with line-2 -> line-1 is dropped and must publish to UI
	orch.speakFor("student-tts-drop", "line-1")
	orch.speakFor("student-tts-drop", "line-2")

	deadline := time.Now().Add(500 * time.Millisecond)
	var sawDropped bool
	for time.Now().Before(deadline) {
		mu.Lock()
		for _, u := range updates {
			if u.FeedbackText == "line-1" {
				sawDropped = true
				break
			}
		}
		mu.Unlock()
		if sawDropped {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(ttsMock.release)
	if !sawDropped {
		t.Fatalf("expected dropped TTS line-1 to be published to UI")
	}
}

func TestPerStringDiagnosticsDisabledByDefault(t *testing.T) {
	var mu sync.Mutex
	var lastUpdate dsp.UIStateUpdate
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {
		mu.Lock()
		lastUpdate = u
		mu.Unlock()
	})
	defer orch.Close()

	rec := &recordingTTSRunner{}
	orch.SetTTSRunner(rec)

	if orch.PerStringDiagnostics() {
		t.Fatalf("expected PerStringDiagnostics to be false by default")
	}

	sessionID := "student-flag-off"
	sess := orch.GetOrCreateSession(sessionID)

	// Feed a muted-B-string E_Minor event while PerStringDiagnostics is false.
	// It must NOT speak any muted/buzz line and must NOT flag B string (index 4) in UIStateUpdate,
	// while normal chord ID & streak coaching still fires.
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:               dsp.ChordEventVersion,
		DetectedChord:         "E_Minor",
		Confidence:            0.84,
		BassNote:              "E2",
		OnsetMs:               1000,
		StringBandEnergy:      []float64{0.18, 0.16, 0.15, 0.14, 0.004, 0.13},
		StringBuzzRatio:       []float64{0.60, 0.58, 0.57, 0.55, 0.35, 0.51},
		StringBroadbandEnergy: []float64{0.22, 0.20, 0.20, 0.19, 0.02, 0.17},
	})
	time.Sleep(50 * time.Millisecond)

	if sess.MistakeLog[MistakeMutedString] != 0 {
		t.Errorf("expected 0 muted-string mistakes when flag is off, got %d", sess.MistakeLog[MistakeMutedString])
	}
	if sess.SuccessStreak != 1 {
		t.Errorf("expected normal streak coaching to advance streak to 1, got %d", sess.SuccessStreak)
	}

	mu.Lock()
	statusB := lastUpdate.StringStatus[4]
	expFlag := lastUpdate.ExperimentalPerString
	mu.Unlock()

	if statusB != "ok" {
		t.Errorf("expected StringStatus[4] to be 'ok' when flag is off, got %q", statusB)
	}
	if expFlag {
		t.Errorf("expected ExperimentalPerString to be false on UIStateUpdate")
	}

	rec.mu.Lock()
	spoken := append([]string(nil), rec.spoken...)
	rec.mu.Unlock()

	for _, line := range spoken {
		if containsStr(line, "muted") || containsStr(line, "buzzing") {
			t.Errorf("did not expect muted/buzz coaching when flag is off, got %q", line)
		}
	}
	if len(spoken) == 0 || !containsStr(spoken[0], "Hold it steady") {
		t.Errorf("expected normal streak coaching ('Hold it steady') to still fire, got %v", spoken)
	}
}

func TestTransitionGapLowerBoundDropsDoubleTrigger(t *testing.T) {
	tmpDir := t.TempDir()
	store, err := memory.NewSQLiteStore(tmpDir + "/gap_lower_bound.db")
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer store.Close()

	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {})
	defer orch.Close()
	orch.SetStore(store)

	sessionID := "student-double-trigger"
	sess := orch.GetOrCreateSession(sessionID)
	sess.setStep(2) // Em -> Am transition, RepsToAdvance = 4

	// 4 clean E_Minor strums -> flips to A_Minor
	for _, ts := range []int64{1000, 1500, 2000, 2500} {
		orch.HandleChordEvent(sessionID, dsp.ChordEvent{
			Version:       dsp.ChordEventVersion,
			DetectedChord: "E_Minor",
			Confidence:    0.95,
			OnsetMs:       ts,
		})
	}

	// Valid switch: 2500 -> 3700 (1200ms) -> BestMs = 1200, flips back to E_Minor
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "A_Minor",
		Confidence:    0.95,
		OnsetMs:       3700,
	})
	best, _, attempts, err := store.GetTransitionTiming(sessionID, "E_Minor", "A_Minor")
	if err != nil || best != 1200 || attempts != 1 {
		t.Fatalf("expected valid Em->Am best=1200 attempts=1, got best=%d attempts=%d err=%v", best, attempts, err)
	}

	// Double-trigger switch: 3700 -> 3740 (40ms < 250ms) -> MUST be rejected
	orch.HandleChordEvent(sessionID, dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.95,
		OnsetMs:       3740,
	})
	badBest, _, badAttempts, err := store.GetTransitionTiming(sessionID, "A_Minor", "E_Minor")
	if err != nil {
		t.Fatalf("GetTransitionTiming error: %v", err)
	}
	if badBest != 0 || badAttempts != 0 {
		t.Fatalf("expected double-trigger (<250ms) not to persist, got best=%d attempts=%d", badBest, badAttempts)
	}
	// Em->Am BestMs must remain unchanged
	bestAfter, _, _, _ := store.GetTransitionTiming(sessionID, "E_Minor", "A_Minor")
	if bestAfter != 1200 {
		t.Fatalf("expected Em->Am BestMs to remain 1200, got %d", bestAfter)
	}
}

func TestConcurrentSetTargetChordAndFastPathRace(t *testing.T) {
	orch := NewOrchestrator(nil, nil, func(u dsp.UIStateUpdate) {})
	defer orch.Close()

	sessionID := "student-race-test"
	_ = orch.GetOrCreateSession(sessionID)

	var wg sync.WaitGroup
	wg.Add(2)

	// Goroutine 1: simulates DataChannel setting target chords concurrently
	go func() {
		defer wg.Done()
		chords := []string{"E_Minor", "A_Minor", "G_Major", "C_Major"}
		for i := 0; i < 60; i++ {
			orch.SetTargetChord(sessionID, chords[i%len(chords)])
		}
	}()

	// Goroutine 2: simulates fast-path chord events arriving concurrently
	go func() {
		defer wg.Done()
		for i := 0; i < 60; i++ {
			orch.HandleChordEvent(sessionID, dsp.ChordEvent{
				Version:       dsp.ChordEventVersion,
				DetectedChord: "E_Minor",
				Confidence:    0.94,
				BassNote:      "E2",
				OnsetMs:       int64(1000 + i*300),
			})
		}
	}()

	wg.Wait()
}
