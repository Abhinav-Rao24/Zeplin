package lessons

import (
	"context"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Abhinav-Rao24/Zeplin/brain"
	"github.com/Abhinav-Rao24/Zeplin/coach"
	"github.com/Abhinav-Rao24/Zeplin/dsp"
	"github.com/Abhinav-Rao24/Zeplin/memory"
	"github.com/Abhinav-Rao24/Zeplin/tts"
)

// Store defines persistence operations needed by the Orchestrator.
type Store interface {
	SaveCurriculumProgress(studentID string, stepID, streak int, completedSteps []int) error
	GetCurriculumProgress(studentID string) (stepID, streak int, completedSteps []int, err error)
	SaveChordProgress(studentID, chordID string, currentStreak, bestStreak, totalStrums, cleanStrums int) error
	GetChordProgress(studentID, chordID string) (currentStreak, bestStreak, totalStrums, cleanStrums int, err error)
	SaveTransitionTiming(studentID, fromChord, toChord string, durationMs int64) (bestMs int64, avgMs float64, attempts int, err error)
	GetTransitionTiming(studentID, fromChord, toChord string) (bestMs int64, avgMs float64, attempts int, err error)
	RecordMistake(studentID, chordName, mistakeType, details string) error
	SaveSession(rec memory.SessionRecord) error
}

// FeedbackPublisher is a function that sends a UI state update to the
// browser client over the LiveKit DataChannel. Injected at construction.
type FeedbackPublisher func(update dsp.UIStateUpdate)

// AgentStateChecker allows the Orchestrator to query the current conversational phase.
type AgentStateChecker interface {
	IsSpeakingOrThinking() bool
}

// BrainRunner abstracts the slow-path LLM conversational turn processor.
type BrainRunner interface {
	ProcessTurn(ctx context.Context, sessionID string, text string) error
}

// TTSRunner abstracts the TTS speech sink.
type TTSRunner interface {
	Speak(text string) error
}

type fastTaskKind int

const (
	fastChord fastTaskKind = iota
	fastSpeechPrep
	fastFallbackFeedback
)

type ttsItem struct {
	sessionID string
	text      string
}

type speechPrepResult struct {
	enriched      string
	shouldCallLLM bool
}

type fastTask struct {
	kind       fastTaskKind
	sessionID  string
	evt        dsp.ChordEvent
	transcript string
	feedback   string
	prepReply  chan speechPrepResult
	done       chan struct{}
}

type llmTask struct {
	ctx       context.Context
	sessionID string
	enriched  string
	done      chan error
}

// Orchestrator is the central pedagogical coordinator. It receives two
// types of input:
//   - HandleChordEvent: structured DSP telemetry from the browser AudioWorklet (fast path)
//   - HandleSpeech: finalized STT transcripts from the student (slow path)
//
// Fast path (chord evaluation, coaching lines, UI updates) and slow path (LLM)
// run on separate goroutines, share no mutable state, and communicate only via channels.
type Orchestrator struct {
	brain           *brain.Brain
	brainRunner     BrainRunner
	tts             *tts.DeepgramStreamTTS
	ttsRunner       TTSRunner
	publisher       FeedbackPublisher
	speechPublisher func(sessionID string, active bool)
	store           Store
	stateChecker    AgentStateChecker

	mu       sync.Mutex
	sessions map[string]*LessonSession // keyed by participant identity

	// Dedicated fast/slow/TTS queues and lifecycle
	fastCh               chan fastTask
	slowCh               chan llmTask
	ttsQueue             *dsp.DropOldestQueue[ttsItem]
	lastSessionID        string
	uiSeq                atomic.Uint64
	llmTimeout           time.Duration
	perStringDiagnostics bool
	policy               coach.Policy
	voiceInput           bool
	latency              *LatencyTracker
	mode                 string
	droppedLateReplies   atomic.Int64
	ctx                  context.Context
	cancel               context.CancelFunc

	// OnInterrupt is invoked when a genuine physical strum arrives while the agent is speaking
	OnInterrupt func(sessionID string)
}

// SetVoiceInput declares whether this build can hear words. Every spoken line
// is chosen from it, so a build without speech recognition never invites a
// reply it cannot hear.
func (o *Orchestrator) SetVoiceInput(enabled bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.voiceInput = enabled
}

// VoiceInput reports whether speech recognition is available.
func (o *Orchestrator) VoiceInput() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.voiceInput
}

// copy returns the script for the current build.
func (o *Orchestrator) copy() Copy { return Copy{VoiceInput: o.VoiceInput()} }

// SetStateChecker wires the agent conversational state checker.
func (o *Orchestrator) SetStateChecker(checker AgentStateChecker) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.stateChecker = checker
}

// SetInterruptHandler wires the barge-in interruption handler.
func (o *Orchestrator) SetInterruptHandler(fn func(sessionID string)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.OnInterrupt = fn
}

// TriggerInterrupt invokes the registered interrupt handler.
func (o *Orchestrator) TriggerInterrupt(sessionID string) {
	o.mu.Lock()
	fn := o.OnInterrupt
	o.mu.Unlock()
	if fn != nil {
		fn(sessionID)
	}
}

// NewOrchestrator creates a new Orchestrator and starts its fast, slow, and TTS worker goroutines.
func NewOrchestrator(b *brain.Brain, t *tts.DeepgramStreamTTS, pub FeedbackPublisher) *Orchestrator {
	ctx, cancel := context.WithCancel(context.Background())
	var runner BrainRunner
	if b != nil {
		runner = b
	}
	var ttsRunner TTSRunner
	if t != nil {
		ttsRunner = t
	}
	o := &Orchestrator{
		brain:       b,
		brainRunner: runner,
		tts:         t,
		ttsRunner:   ttsRunner,
		publisher:   pub,
		sessions:    make(map[string]*LessonSession),
		fastCh:      make(chan fastTask, 64),
		slowCh:      make(chan llmTask, 16),
		ttsQueue:    dsp.NewDropOldestQueue[ttsItem](1),
		llmTimeout:  8 * time.Second,
		policy:      coach.DefaultPolicy(),
		latency:     NewLatencyTracker(256),
		mode:        "livekit",
		ctx:         ctx,
		cancel:      cancel,
	}
	go o.fastPathLoop()
	go o.slowPathLoop()
	go o.ttsLoop()
	return o
}

// Close shuts down the orchestrator's background worker goroutines.
func (o *Orchestrator) Close() {
	if o.cancel != nil {
		o.cancel()
	}
	if o.ttsQueue != nil {
		o.ttsQueue.Close()
	}
}

// SetBrainRunner overrides the slow-path LLM runner (useful for tests).
func (o *Orchestrator) SetBrainRunner(runner BrainRunner) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.brainRunner = runner
}

// SetTTSRunner overrides the TTS runner (useful for tests).
func (o *Orchestrator) SetTTSRunner(runner TTSRunner) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ttsRunner = runner
}

// SetTTSRunnerIfUnset installs a speech sink only when none is present, so a
// local-mode line sink never displaces a real TTS engine.
func (o *Orchestrator) SetTTSRunnerIfUnset(runner TTSRunner) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ttsRunner != nil {
		return false
	}
	o.ttsRunner = runner
	return true
}

// SetTTSQueueCap configures the bounded capacity of the TTS queue.
func (o *Orchestrator) SetTTSQueueCap(capacity int) {
	if o.ttsQueue != nil {
		o.ttsQueue.SetCapacity(capacity)
	}
}

// TTSDropped returns the number of stale TTS lines dropped when replaced or overflowed.
func (o *Orchestrator) TTSDropped() int64 {
	if o.ttsQueue == nil {
		return 0
	}
	return o.ttsQueue.Dropped()
}

// TTSQueueDepth returns the current depth of the TTS queue.
func (o *Orchestrator) TTSQueueDepth() int {
	if o.ttsQueue == nil {
		return 0
	}
	return o.ttsQueue.Len()
}

// SetLLMTimeout configures the per-turn timeout for the slow LLM path.
func (o *Orchestrator) SetLLMTimeout(d time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.llmTimeout = d
}

// SetPerStringDiagnostics enables or disables experimental per-string muted/buzz detection.
func (o *Orchestrator) SetPerStringDiagnostics(enabled bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.perStringDiagnostics = enabled
}

// PerStringDiagnostics returns whether experimental per-string diagnostics are enabled.
func (o *Orchestrator) PerStringDiagnostics() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.perStringDiagnostics
}

// DroppedLateReplies returns the number of LLM replies dropped because they exceeded llmTimeout.
func (o *Orchestrator) DroppedLateReplies() int64 {
	return o.droppedLateReplies.Load()
}

func (o *Orchestrator) fastPathLoop() {
	for {
		select {
		case <-o.ctx.Done():
			return
		case task := <-o.fastCh:
			switch task.kind {
			case fastChord:
				o.handleChordEventFast(task.sessionID, task.evt)
				if task.done != nil {
					close(task.done)
				}
			case fastSpeechPrep:
				res := o.prepareSpeechOnFastPath(task.sessionID, task.transcript)
				if task.prepReply != nil {
					task.prepReply <- res
				}
				if task.done != nil {
					close(task.done)
				}
			case fastFallbackFeedback:
				sess := o.GetOrCreateSession(task.sessionID)
				o.publishState(sess, dsp.ChordEvent{}, task.feedback)
				if task.done != nil {
					close(task.done)
				}
			}
		}
	}
}

func (o *Orchestrator) slowPathLoop() {
	for {
		select {
		case <-o.ctx.Done():
			return
		case task := <-o.slowCh:
			err := o.runLLMTurn(task)
			if task.done != nil {
				task.done <- err
			}
		}
	}
}

func (o *Orchestrator) runLLMTurn(task llmTask) error {
	o.mu.Lock()
	runner := o.brainRunner
	timeout := o.llmTimeout
	o.mu.Unlock()

	if runner == nil {
		return nil
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	turnCtx, cancel := context.WithTimeout(task.ctx, timeout)
	defer cancel()

	resCh := make(chan error, 1)
	go func() {
		resCh <- runner.ProcessTurn(turnCtx, task.sessionID, task.enriched)
	}()

	select {
	case err := <-resCh:
		if turnCtx.Err() != nil {
			o.droppedLateReplies.Add(1)
			log.Printf("[Orchestrator] Dropped late LLM reply for %s (timeout %v)", task.sessionID, timeout)
			return turnCtx.Err()
		}
		return err
	case <-turnCtx.Done():
		o.droppedLateReplies.Add(1)
		log.Printf("[Orchestrator] Dropped late LLM reply for %s (exceeded %v)", task.sessionID, timeout)
		return turnCtx.Err()
	}
}

func (o *Orchestrator) ttsLoop() {
	for {
		item, ok := o.ttsQueue.Pop(o.ctx)
		if !ok {
			return
		}
		o.mu.Lock()
		runner := o.ttsRunner
		o.mu.Unlock()
		if runner != nil {
			var err error
			if sf, ok := runner.(interface {
				SpeakFor(sessionID, text string) error
			}); ok {
				err = sf.SpeakFor(item.sessionID, item.text)
			} else {
				err = runner.Speak(item.text)
			}
			if err != nil {
				log.Printf("[TTS] Speak failed (%v); publishing coaching line to UI", err)
				o.publishFallbackFeedback(item.sessionID, item.text)
			}
		}
	}
}

func (o *Orchestrator) publishFallbackFeedback(sessionID, text string) {
	if sessionID == "" {
		o.mu.Lock()
		sessionID = o.lastSessionID
		o.mu.Unlock()
	}
	if sessionID == "" {
		sessionID = "student-1"
	}
	done := make(chan struct{})
	select {
	case o.fastCh <- fastTask{
		kind:      fastFallbackFeedback,
		sessionID: sessionID,
		feedback:  text,
		done:      done,
	}:
	case <-o.ctx.Done():
		return
	}
	select {
	case <-done:
	case <-o.ctx.Done():
	}
}

// SetPublisher injects or updates the FeedbackPublisher after room initialization.
func (o *Orchestrator) SetPublisher(pub FeedbackPublisher) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.publisher = pub
}

// SetStore injects a persistent SQLite store into the Orchestrator.
func (o *Orchestrator) SetStore(s Store) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.store = s
}

// GetOrCreateSession returns the LessonSession for a participant, creating
// one on first contact. If a store is available, it restores previous curriculum progress.
func (o *Orchestrator) GetOrCreateSession(sessionID string) *LessonSession {
	o.mu.Lock()
	defer o.mu.Unlock()
	if sess, ok := o.sessions[sessionID]; ok {
		return sess
	}
	sess := NewLessonSession(sessionID, sessionID)
	if o.store != nil {
		stepID, streak, _, err := o.store.GetCurriculumProgress(sessionID)
		if err == nil && stepID > 0 {
			sess.setStep(stepID - 1)
			sess.SuccessStreak = streak
			log.Printf("[Orchestrator] Resumed curriculum at step %d (streak %d) for %s", stepID, streak, sessionID)
		}
	}
	o.sessions[sessionID] = sess
	log.Printf("[Orchestrator] New lesson session started for participant: %s", sessionID)
	return sess
}

// StartSession initializes the lesson for a participant, publishes initial state,
// and gives the introductory verbal prompt.
func (o *Orchestrator) StartSession(sessionID string) {
	sess := o.GetOrCreateSession(sessionID)

	sess.mu.Lock()
	// Reset audio-clock-derived timestamps on session start/reconnect so a
	// restarted browser audio clock never produces a negative or stale gap.
	sess.LastCleanChord = ""
	sess.LastCleanTimestampMs = 0
	sess.LastTransition = nil
	sess.ResetStrumHold()
	sess.ResetAttemptCoaching()
	sess.mu.Unlock()

	o.mu.Lock()
	if !sess.lastGreetingAt.IsZero() && time.Since(sess.lastGreetingAt) < 3*time.Second {
		o.mu.Unlock()
		return
	}
	sess.lastGreetingAt = time.Now()
	o.mu.Unlock()

	_, _, currIdx := sess.SnapshotStep()
	greeting := o.copy().Greeting(currIdx > 0)

	o.speak(greeting)
	o.publishState(sess, dsp.ChordEvent{}, greeting)
}

// snapshotChordProgress saves the current chord's active streak and total/clean strum counts to SQLite.
func (o *Orchestrator) snapshotChordProgress(sess *LessonSession) {
	if o.store == nil || sess == nil {
		return
	}
	sess.mu.Lock()
	chordID := sess.CurrentStep.TargetChord
	streak := sess.SuccessStreak
	total := sess.TotalStrums
	clean := sess.TotalCorrect
	sess.mu.Unlock()

	if chordID == "" {
		return
	}
	if err := o.store.SaveChordProgress(sess.SessionID, chordID, streak, streak, total, clean); err != nil {
		log.Printf("[Orchestrator] Warning: failed to snapshot chord progress for %s/%s: %v", sess.SessionID, chordID, err)
	}
}

// restoreChordProgress loads saved progress for the current chord from SQLite and updates the session streak.
func (o *Orchestrator) restoreChordProgress(sess *LessonSession) {
	if o.store == nil || sess == nil {
		return
	}
	sess.mu.Lock()
	chordID := sess.CurrentStep.TargetChord
	sess.mu.Unlock()

	if chordID == "" {
		return
	}
	curStreak, bestStreak, _, _, err := o.store.GetChordProgress(sess.SessionID, chordID)
	if err == nil {
		sess.mu.Lock()
		sess.SuccessStreak = curStreak
		sess.mu.Unlock()
		log.Printf("[Orchestrator] Restored chord progress for %s/%s: current_streak=%d, best_streak=%d",
			sess.SessionID, chordID, curStreak, bestStreak)
	}
}

// AdvanceChord advances to the next curriculum step, saving the old chord progress and restoring the new one.
func (o *Orchestrator) AdvanceChord(sessionID string) {
	sess := o.GetOrCreateSession(sessionID)

	// 1. Snapshot current chord progress to SQLite
	o.snapshotChordProgress(sess)

	// 2. Move curriculum forward
	advanced := sess.AdvanceStep()
	if !advanced {
		msg := o.copy().FinalStep()
		o.speak(msg)
		o.publishState(sess, dsp.ChordEvent{}, msg)
		return
	}

	// 3. Restore any prior progress on the new chord
	o.restoreChordProgress(sess)

	// 4. Persist new curriculum position
	if o.store != nil {
		sess.mu.Lock()
		currIdx := sess.CurriculumIdx
		streak := sess.SuccessStreak
		sess.mu.Unlock()
		_ = o.store.SaveCurriculumProgress(sess.SessionID, currIdx+1, streak, nil)
	}

	// 5. Speak + publish state update
	sess.mu.Lock()
	nextStep := sess.CurrentStep
	target := nextStep.TargetChord
	shouldSpeakAnchor := nextStep.Exercise == ExerciseTransition && !sess.AnchorCueSpoken
	if shouldSpeakAnchor {
		sess.AnchorCueSpoken = true
	}
	sess.mu.Unlock()

	nextDef := ChordByName(target)
	targetDisplay := target
	if nextDef != nil {
		targetDisplay = nextDef.DisplayName
	}
	msg := o.copy().NextChord(targetDisplay)
	if shouldSpeakAnchor {
		msg = o.copy().NextTransition(targetDisplay, displayName(nextStep.SecondChord), FormatAnchorCue(nextStep.TargetChord, nextStep.SecondChord))
	}
	o.speak(msg)
	o.publishState(sess, dsp.ChordEvent{}, msg)
}

// SetTargetChordQuiet updates target chord without triggering speech.
func (o *Orchestrator) SetTargetChordQuiet(sessionID, chordName string) {
	sess := o.GetOrCreateSession(sessionID)
	def := ChordByName(chordName)
	if def == nil {
		return
	}
	// Snapshot before switching
	o.snapshotChordProgress(sess)

	sess.mu.Lock()
	sess.CurrentStep.TargetChord = chordName
	sess.SuccessStreak = 0
	sess.ResetStrumHold()
	sess.mu.Unlock()

	// Restore progress for newly selected chord
	o.restoreChordProgress(sess)
}

// SetTargetChord switches the active target chord, snapshots previous progress, restores new progress, and provides spoken instruction.
func (o *Orchestrator) SetTargetChord(sessionID, chordName string) {
	sess := o.GetOrCreateSession(sessionID)
	def := ChordByName(chordName)
	if def == nil {
		return
	}
	sess.mu.Lock()
	if sess.CurrentStep.TargetChord == chordName {
		sess.mu.Unlock()
		return
	}
	sess.mu.Unlock()

	// 1. Snapshot current chord progress before voluntary switch
	o.snapshotChordProgress(sess)

	// 2. Switch target chord
	sess.mu.Lock()
	sess.CurrentStep.TargetChord = chordName
	sess.SuccessStreak = 0
	sess.ResetStrumHold()
	sess.mu.Unlock()

	// 3. Restore saved progress for newly targeted chord
	o.restoreChordProgress(sess)

	msg := o.copy().SwitchChord(def.DisplayName)
	o.speak(msg)
	o.publishState(sess, dsp.ChordEvent{}, msg)
}

// SetTalkActive records whether the student is holding push-to-talk.
func (o *Orchestrator) SetTalkActive(sessionID string, active bool) {
	sess := o.GetOrCreateSession(sessionID)
	sess.mu.Lock()
	sess.TalkActive = active
	sess.mu.Unlock()
}

// TalkActive reports whether push-to-talk is held for a session.
func (o *Orchestrator) TalkActive(sessionID string) bool {
	sess := o.GetOrCreateSession(sessionID)
	sess.mu.Lock()
	defer sess.mu.Unlock()
	return sess.TalkActive
}

// SetVerifiedTurn marks whether the agent is answering a transcript that passed
// the voice gates.
func (o *Orchestrator) SetVerifiedTurn(sessionID string, verified bool) {
	sess := o.GetOrCreateSession(sessionID)
	sess.mu.Lock()
	sess.VerifiedTurn = verified
	sess.mu.Unlock()
}

// SinceChordOnset reports how long ago the last strum was heard, or -1 when no
// strum has been heard in this session yet.
func (o *Orchestrator) SinceChordOnset(sessionID string) time.Duration {
	sess := o.GetOrCreateSession(sessionID)
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.LastChordOnset.IsZero() {
		return -1
	}
	return time.Since(sess.LastChordOnset)
}

// SetSpeechActive sets the VAD gate for chord suppression.
// While speech is active, chord events are silently dropped to prevent
// vocal formants from polluting the chromagram analysis.
func (o *Orchestrator) SetSpeechActive(sessionID string, active bool) {
	sess := o.GetOrCreateSession(sessionID)
	sess.mu.Lock()
	changed := sess.SpeechActive != active
	sess.SpeechActive = active
	sess.mu.Unlock()
	// The client's AudioWorklet suppresses chord events while this window is
	// open, so a transition has to reach it. It travels on its own channel, not
	// the state publisher: a speech window is not a lesson update, and sending
	// one every time a player starts or stops talking would drown the state
	// stream. Only transitions are sent.
	if changed && o.speechPublisher != nil {
		o.speechPublisher(sessionID, active)
	}
}

// SetSpeechPublisher wires the speech-window channel. Transport supplies it:
// LiveKit sends it as a datachannel event, local mode over SSE.
func (o *Orchestrator) SetSpeechPublisher(pub func(sessionID string, active bool)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.speechPublisher = pub
}

// Barge-in thresholds. A strum only interrupts Zeplin when it is both loud
// enough to be the player rather than speaker bleed, and confident enough that
// the engine agrees it heard a chord. Exposed through /api/status so the client
// applies exactly the same rule instead of keeping its own copy.
const (
	BargeInRmsDBFS       = -28.0
	BargeInMinConfidence = 0.70
)

// ClearPendingSpeech drops every queued utterance for all sessions and reports
// how many were discarded. Used on barge-in so a line queued before the
// interruption does not start playing after it.
func (o *Orchestrator) ClearPendingSpeech() int {
	if o.ttsQueue == nil {
		return 0
	}
	dropped := 0
	for {
		if _, ok := o.ttsQueue.TryPop(); !ok {
			break
		}
		dropped++
	}
	if dropped > 0 {
		log.Printf("[Barge-In] Dropped %d queued coaching line(s)", dropped)
	}
	return dropped
}

// ── Chord Event Handler ────────────────────────────────────────────────────

// HandleChordEvent dispatches a confirmed chord detection onto the dedicated fast-path
// goroutine and waits for the non-blocking rule evaluation and UI update to complete.
// Fast-path evaluation never waits on Groq or TTS calls.
func (o *Orchestrator) HandleChordEvent(sessionID string, evt dsp.ChordEvent) {
	done := make(chan struct{})
	select {
	case o.fastCh <- fastTask{
		kind:      fastChord,
		sessionID: sessionID,
		evt:       evt,
		done:      done,
	}:
	case <-o.ctx.Done():
		return
	}
	select {
	case <-done:
	case <-o.ctx.Done():
	}
}

func (o *Orchestrator) handleChordEventFast(sessionID string, evt dsp.ChordEvent) {
	if evt.Version != dsp.ChordEventVersion {
		log.Printf("[Orchestrator] Rejecting ChordEvent %q with unsupported version %d (want %d)",
			evt.EventID, evt.Version, dsp.ChordEventVersion)
		return
	}

	o.mu.Lock()
	o.lastSessionID = sessionID
	o.mu.Unlock()
	sess := o.GetOrCreateSession(sessionID)

	// ── Milestone 2: Instrument Strum Barge-In with Acoustic Echo Guard ────
	// If Zeplin is speaking and a genuine physical strum arrives (energy > -28 dBFS and confidence >= 0.70):
	// Instantly trigger barge-in to stop TTS speech and yield the floor to the instrument.
	// Low-level speaker bleed transients (< -28 dBFS) are guarded and dropped.
	if evt.RmsDBFS >= BargeInRmsDBFS && evt.Confidence >= BargeInMinConfidence {
		o.TriggerInterrupt(sessionID)
	}

	sess.mu.Lock()
	sess.LastChordOnset = time.Now()
	sess.mu.Unlock()

	target := sess.ActiveTarget()
	targetDef := ChordByName(target)
	onsetMs := eventOnsetMs(evt)

	log.Printf("[Orchestrator] Chord: detected=%q target=%q bass=%s conf=%.2f inv=%v onset=%dms",
		evt.DetectedChord, target, evt.BassNote, evt.Confidence, evt.Inversion, onsetMs)

	var mutedIssues, buzzIssues []int
	if o.PerStringDiagnostics() {
		mutedIssues, buzzIssues = diagnoseStrings(evt, targetDef)
	}

	// ── Telemetry Recording (Milestone 3) ─────────────────────────────────
	// Always record detected strum telemetry so recent strums are tracked accurately
	var issueNames []string
	for _, idx := range mutedIssues {
		issueNames = append(issueNames, stringIndexToName(idx))
	}
	for _, idx := range buzzIssues {
		issueNames = append(issueNames, stringIndexToName(idx)+" (buzz)")
	}
	isClean := (evt.DetectedChord == target && !evt.Inversion && len(mutedIssues) == 0 && len(buzzIssues) == 0)
	sess.RecordStrum(StrumRecord{
		Timestamp:     time.Now(),
		DetectedChord: evt.DetectedChord,
		TargetChord:   target,
		Confidence:    evt.Confidence,
		Inversion:     evt.Inversion,
		BassNote:      evt.BassNote,
		MutedStrings:  issueNames,
		IsCorrect:     isClean,
	})

	// ── Feedback-policy bookkeeping ────────────────────────────────────────
	// One strum has passed, clean or not. The coaching policy uses these
	// counters to space its corrections (see coach/policy.go).
	sess.mu.Lock()
	sess.StrumsSinceCue++
	if isClean {
		sess.CleanSinceCue++
	}
	sess.mu.Unlock()

	// ── VAD & Conversational Turn Gate ─────────────────────────────────────
	// Suppress lesson progression and automated feedback while student voice is actively speaking,
	// or while the agent is engaged in a conversational turn (thinking or speaking).
	sess.mu.Lock()
	speechActive := sess.SpeechActive
	sess.mu.Unlock()
	if speechActive {
		log.Printf("[Orchestrator] Chord progression suppressed (speech active): %s", evt.DetectedChord)
		return
	}

	o.mu.Lock()
	checker := o.stateChecker
	o.mu.Unlock()
	sess.mu.Lock()
	verifiedTurn := sess.VerifiedTurn
	sess.mu.Unlock()
	// Only a turn that came from a real, final, confident transcript may hold
	// the coaching back. A hallucinated partial used to switch coaching off for
	// the rest of the session.
	if checker != nil && checker.IsSpeakingOrThinking() && verifiedTurn {
		log.Printf("[Orchestrator] Chord verbal feedback suppressed (conversational turn active): %s", evt.DetectedChord)
		// Still update visual fretboard status silently without spoken critique
		o.publishState(sess, evt, "")
		return
	}

	// ── Case 1: Correct chord, clean voicing ─────────────────────────────
	if isClean {
		step, _, _ := sess.SnapshotStep()
		var transitionMeasured *dsp.TransitionStats

		if step.Exercise == ExerciseTransition && onsetMs > 0 {
			const minTransitionGapMs = 250
			const maxTransitionGapMs = 30000
			sess.mu.Lock()
			prevChord := sess.LastCleanChord
			prevTs := sess.LastCleanTimestampMs
			gapMs := onsetMs - prevTs
			if prevChord != "" && prevChord != target && prevTs > 0 && gapMs >= minTransitionGapMs && gapMs <= maxTransitionGapMs {
				key := prevChord + "->" + target
				st := sess.TransitionHistory[key]
				if st == nil {
					st = &dsp.TransitionStats{
						FromChord: prevChord,
						ToChord:   target,
						BestMs:    gapMs,
						AvgMs:     float64(gapMs),
						Attempts:  1,
					}
					sess.TransitionHistory[key] = st
				} else {
					if gapMs < st.BestMs {
						st.BestMs = gapMs
					}
					w := st.Attempts
					if w > 4 {
						w = 4
					}
					st.AvgMs = (st.AvgMs*float64(w) + float64(gapMs)) / float64(w+1)
					st.Attempts++
				}
				st.LastMs = gapMs
				cp := *st
				transitionMeasured = &cp
				sess.LastTransition = transitionMeasured
			}
			sess.LastCleanChord = target
			sess.LastCleanTimestampMs = onsetMs
			sess.mu.Unlock()

			if transitionMeasured != nil && o.store != nil {
				bestMs, avgMs, attempts, err := o.store.SaveTransitionTiming(
					sess.SessionID, transitionMeasured.FromChord, transitionMeasured.ToChord, transitionMeasured.LastMs,
				)
				if err == nil {
					transitionMeasured.BestMs = bestMs
					transitionMeasured.AvgMs = avgMs
					transitionMeasured.Attempts = attempts
					sess.mu.Lock()
					sess.LastTransition = transitionMeasured
					sess.mu.Unlock()
				}
			}
		}

		_, strumCV, enoughForRhythm := sess.RecordStrumOnset(onsetMs)
		streak := sess.IncrStreak()

		// Clear error-path coaching flags after a clean strum
		sess.mu.Lock()
		sess.CoachedInversion = false
		sess.CoachedMutedOrBuzz = false
		sess.CoachedWrongChord = false
		sess.mu.Unlock()

		if streak >= step.RepsToAdvance {
			o.onExerciseComplete(sess, evt)
		} else {
			if transitionMeasured != nil {
				msg := formatTransitionCoaching(transitionMeasured, "")
				o.speakAttemptOnce(sess, &sess.CoachedTransition, sessionID, msg)
				o.publishState(sess, evt, msg)
				return
			}
			// Coach strum regularity only after 3+ strums that are clearly uneven (CV >= 0.25)
			if enoughForRhythm && strumCV >= 0.25 {
				msg := "Keep your strums steady — try counting an even beat."
				if o.speakAttemptOnce(sess, &sess.StrumRhythmCoached, sessionID, msg) {
					o.publishState(sess, evt, msg)
					return
				}
			}
			// Sparse positive reinforcement — not every strum, only key moments.
			if streak == 1 {
				o.speakAttemptOnce(sess, &sess.CoachedHoldStart, sessionID, "Good. Hold it steady.")
			} else if streak == step.RepsToAdvance-1 {
				o.speakAttemptOnce(sess, &sess.CoachedOneMore, sessionID, "One more.")
			}
			o.publishState(sess, evt, "")
		}
		return
	}

	// ── Case 2: Correct chord, wrong bass (inversion / stray open string) ─
	if evt.DetectedChord == target && evt.Inversion {
		sess.RecordMistake(MistakeInversion)
		if o.store != nil {
			_ = o.store.RecordMistake(sess.SessionID, target, string(MistakeInversion), evt.BassNote)
		}
		sess.ResetStreak()
		decision := o.coachDecide(sess, coach.KindWrongBass, target, evt.DetectedChord, stringIndexForNote(evt.BassNote), evt.BassNote, evt)
		msg, _ := o.applyCue(sess, sessionID, decision, evt)
		o.publishState(sess, evt, msg)
		return
	}

	// ── Case 3: Correct chord name, but one string muted or buzzing ─────
	if evt.DetectedChord == target && (len(mutedIssues) > 0 || len(buzzIssues) > 0) {
		sess.RecordMistake(MistakeMutedString)
		problemIdx := -1
		kind := coach.KindMutedString
		if len(mutedIssues) > 0 {
			problemIdx = mutedIssues[0]
		} else {
			problemIdx = buzzIssues[0]
			kind = coach.KindBuzz
		}
		if o.store != nil {
			_ = o.store.RecordMistake(sess.SessionID, target, string(MistakeMutedString), stringIndexToName(problemIdx))
		}
		sess.ResetStreak()
		decision := o.coachDecide(sess, kind, target, evt.DetectedChord, problemIdx, evt.BassNote, evt)
		msg, _ := o.applyCue(sess, sessionID, decision, evt)
		o.publishState(sess, evt, msg)
		return
	}

	// ── Case 4: Wrong chord entirely ──────────────────────────────────────
	sess.RecordMistake(MistakeWrongChord)
	if o.store != nil {
		_ = o.store.RecordMistake(sess.SessionID, target, string(MistakeWrongChord), evt.DetectedChord)
	}
	sess.ResetStreak()

	// The policy decides whether this strum is worth a spoken line at all. A
	// weak or ambiguous match is not asserted as a mistake; the screen still
	// shows what was heard, so the student can see it without being told.
	decision := o.coachDecide(sess, coach.KindWrongChord, target, evt.DetectedChord, -1, evt.BassNote, evt)
	msg, _ := o.applyCue(sess, sessionID, decision, evt)
	o.publishState(sess, evt, msg)
}

// onExerciseComplete handles curriculum advancement when the streak target is reached.
func (o *Orchestrator) onExerciseComplete(sess *LessonSession, evt dsp.ChordEvent) {
	step, _, _ := sess.SnapshotStep()

	if step.Exercise == ExerciseTransition {
		sess.mu.Lock()
		tr := sess.LastTransition
		sess.mu.Unlock()

		sess.FlipTransition()
		newTarget := sess.ActiveTarget()
		if def := ChordByName(newTarget); def != nil {
			var msg string
			if tr != nil && tr.ToChord == evt.DetectedChord && tr.LastMs > 0 {
				msg = formatTransitionCoaching(tr, def.DisplayName)
			} else {
				msg = o.copy().NextTransition(displayName(evt.DetectedChord), def.DisplayName, "")
			}
			o.speak(msg)
			o.publishState(sess, evt, msg)
		}
		return
	}

	// Advance to next curriculum step
	advanced := sess.AdvanceStep()
	if advanced {
		nextStep, nextStreak, nextIdx := sess.SnapshotStep()
		if o.store != nil {
			_ = o.store.SaveCurriculumProgress(sess.SessionID, nextIdx+1, nextStreak, nil)
		}
		nextDef := ChordByName(nextStep.TargetChord)
		if nextDef != nil {
			msg := o.copy().LearnedChord(nextDef.DisplayName)
			sess.mu.Lock()
			shouldSpeakAnchor := nextStep.Exercise == ExerciseTransition && !sess.AnchorCueSpoken
			if shouldSpeakAnchor {
				sess.AnchorCueSpoken = true
			}
			sess.mu.Unlock()
			if shouldSpeakAnchor {
				msg = o.copy().LearnedTransition(nextDef.DisplayName, displayName(nextStep.SecondChord), FormatAnchorCue(nextStep.TargetChord, nextStep.SecondChord))
			}
			o.speak(msg)
			o.publishState(sess, evt, msg)
		}
	} else {
		o.speak(o.copy().AllDone())
		o.publishState(sess, evt, "All done!")
	}
}

// CloseSession finalizes and logs a completed practice session to SQLite.
func (o *Orchestrator) CloseSession(sessionID string) {
	o.mu.Lock()
	sess, ok := o.sessions[sessionID]
	if ok {
		delete(o.sessions, sessionID)
	}
	o.mu.Unlock()

	if !ok || o.store == nil {
		return
	}

	ended := time.Now()
	dur := int(ended.Sub(sess.StartedAt).Seconds())
	rec := memory.SessionRecord{
		ID:                fmt.Sprintf("sess_%s_%d", sessionID, sess.StartedAt.Unix()),
		StudentID:         sessionID,
		StartedAt:         sess.StartedAt,
		EndedAt:           ended,
		DurationSec:       dur,
		TotalStrums:       sess.TotalStrums,
		CleanStrums:       sess.TotalCorrect,
		TuningOffsetCents: sess.TuningOffsetCents,
	}
	if err := o.store.SaveSession(rec); err != nil {
		log.Printf("[Orchestrator] Error saving session record: %v", err)
	} else {
		log.Printf("[Orchestrator] Practice session saved to SQLite for %s (%d strums, %ds)", sessionID, sess.TotalStrums, dur)
	}
}

// ── Speech Handler ─────────────────────────────────────────────────────────

// HandleSpeech prepares immutable lesson context on the fast-path goroutine via channels
// and dispatches LLM conversation turns onto the dedicated slow-path queue/goroutine.
func (o *Orchestrator) HandleSpeech(ctx context.Context, sessionID string, transcript string) {
	prepReply := make(chan speechPrepResult, 1)
	select {
	case o.fastCh <- fastTask{
		kind:       fastSpeechPrep,
		sessionID:  sessionID,
		transcript: transcript,
		prepReply:  prepReply,
	}:
	case <-ctx.Done():
		return
	case <-o.ctx.Done():
		return
	}

	var prep speechPrepResult
	select {
	case prep = <-prepReply:
	case <-ctx.Done():
		return
	case <-o.ctx.Done():
		return
	}

	if !prep.shouldCallLLM {
		return
	}

	log.Printf("[Orchestrator] Routing speech to brain: %q", transcript)
	done := make(chan error, 1)
	select {
	case o.slowCh <- llmTask{
		ctx:       ctx,
		sessionID: sessionID,
		enriched:  prep.enriched,
		done:      done,
	}:
	case <-ctx.Done():
		return
	case <-o.ctx.Done():
		return
	}

	select {
	case err := <-done:
		if err != nil {
			log.Printf("[Orchestrator] Brain error (%v); publishing canned fallback and keeping session alive", err)
			canned := "I hit a quick snag thinking—keep strumming and I'll catch up."
			o.publishFallbackFeedback(sessionID, canned)
			o.speakFor(sessionID, canned)
		}
	case <-ctx.Done():
	case <-o.ctx.Done():
	}
}

func (o *Orchestrator) prepareSpeechOnFastPath(sessionID string, transcript string) speechPrepResult {
	sess := o.GetOrCreateSession(sessionID)

	var lines []string
	requestedChord := extractRequestedChord(transcript)
	if requestedChord != "" {
		o.SetTargetChordQuiet(sessionID, requestedChord)
		def := ChordByName(requestedChord)
		display := requestedChord
		if def != nil {
			display = def.DisplayName
		}
		o.publishState(sess, dsp.ChordEvent{}, fmt.Sprintf("Switched target to %s.", display))
		lines = append(lines, fmt.Sprintf("[Action]: Target chord successfully changed to %s on student request.", display))
		lines = append(lines, fmt.Sprintf("[Tutor Instruction]: Confirm the chord switch to %s cheerfully and briefly guide their finger placements.", display))
	} else if isAdvanceIntent(transcript) {
		o.AdvanceChord(sessionID)
		return speechPrepResult{shouldCallLLM: false}
	} else if isStrumPerformanceInquiry(transcript) {
		step, streak, _ := sess.SnapshotStep()
		lines = append(lines, fmt.Sprintf("[Lesson]: Exercise: %s (Target: %s, streak %d/%d)",
			step.Name, displayName(step.TargetChord), streak, step.RepsToAdvance))
		lastStrum, hasStrum := sess.LastStrumSnapshot()
		if !hasStrum {
			lines = append(lines, "[Recent Strum Telemetry]: No guitar strum detected in this session yet.")
			lines = append(lines, "[Tutor Instruction]: The student asked how their strum sounded, but no strum was detected yet. Tell them directly you didn't catch a strum yet and invite them to strum clearly close to the mic. Do NOT guess.")
		} else {
			lines = append(lines, fmt.Sprintf("[Recent Strum Telemetry (last 5)]:\n%s", sess.FormatRecentTelemetry()))
			lines = append(lines, fmt.Sprintf("[Most Recent Strum Fact]: Detected as %s (confidence %.0f%%, bass %s)",
				displayName(lastStrum.DetectedChord), lastStrum.Confidence*100, lastStrum.BassNote))
			lines = append(lines, "[Tutor Instruction]: The student asked about their playing. Answer factually using [Most Recent Strum Fact].")
		}
	} else if isGuitarTheoryOrKnowledgeQuestion(transcript) {
		step, _, _ := sess.SnapshotStep()
		lines = append(lines, fmt.Sprintf("[Lesson Context]: Currently practicing %s.", displayName(step.TargetChord)))
		lines = append(lines, "[Tutor Instruction]: The student is asking a music theory, guitar anatomy, or technique question. Answer directly, clearly, and concisely in 1-2 spoken sentences (under 30 words). Be factually accurate, encouraging, and do NOT demand a strum.")
	} else {
		lines = append(lines, "[Instruction]: The student is asking a conversational question or checking the mic (e.g. 'Can you hear me?', 'Who are you?'). Respond directly, naturally, and warmly in 1-2 spoken sentences. Do NOT lecture them about practicing or chords.")
	}
	lines = append(lines, fmt.Sprintf("[Student says]: %s", transcript))

	return speechPrepResult{
		enriched:      strings.Join(lines, "\n"),
		shouldCallLLM: true,
	}
}

// ── Tuning Calibration ─────────────────────────────────────────────────────

// HandleTuningCalibration receives a single-string F0 measurement during
// the session-start tuning check and evaluates deviation from A=440 Hz.
func (o *Orchestrator) HandleTuningCalibration(sessionID string, evt dsp.TuningCalibrationEvent) {
	sess := o.GetOrCreateSession(sessionID)

	// Open low E string reference: E2 = 82.41 Hz in standard A=440 tuning.
	const referenceE2Hz = 82.41
	offsetCents := 1200 * math.Log2(evt.Hz/referenceE2Hz)

	sess.mu.Lock()
	sess.TuningOffsetCents = offsetCents
	sess.TuningCalibrated = true
	sess.mu.Unlock()

	log.Printf("[Tuning] %s at %.1f Hz → offset %.1f cents", evt.Note, evt.Hz, offsetCents)

	if math.Abs(offsetCents) > 20 {
		o.speak(o.copy().TuningResult(math.Abs(offsetCents), offsetCents < 0))
	} else {
		o.speak(o.copy().TuningOK())
	}
}

// ── Internal Helpers ───────────────────────────────────────────────────────

func (o *Orchestrator) speak(text string) {
	o.speakFor("", text)
}

func (o *Orchestrator) speakFor(sessionID, text string) {
	log.Printf("[TTS] %q", text)
	o.mu.Lock()
	hasRunner := o.ttsRunner != nil
	if sessionID == "" {
		sessionID = o.lastSessionID
	}
	o.mu.Unlock()
	if !hasRunner {
		return
	}
	if dropped, wasDropped := o.ttsQueue.PushReturningDropped(ttsItem{sessionID: sessionID, text: text}); wasDropped {
		log.Printf("[TTS] Dropped stale queued utterance (%q); publishing to UI", dropped.text)
		o.publishFallbackAsync(dropped.sessionID, dropped.text)
	}
}

// speakAttemptOnce speaks text at most once per attempt (until flag is reset on
// FlipTransition, AdvanceStep, or clean strum).
func (o *Orchestrator) speakAttemptOnce(sess *LessonSession, flag *bool, sessionID, text string) bool {
	sess.mu.Lock()
	if *flag {
		sess.mu.Unlock()
		return false
	}
	*flag = true
	sess.mu.Unlock()
	o.speakFor(sessionID, text)
	return true
}

func (o *Orchestrator) publishFallbackAsync(sessionID, text string) {
	if sessionID == "" {
		sessionID = "student-1"
	}
	select {
	case o.fastCh <- fastTask{
		kind:      fastFallbackFeedback,
		sessionID: sessionID,
		feedback:  text,
	}:
	default:
	}
}

// PublishFeedback pushes conversational text or tip to the UI.
func (o *Orchestrator) PublishFeedback(sessionID string, feedback string) {
	sess := o.GetOrCreateSession(sessionID)
	o.publishState(sess, dsp.ChordEvent{}, feedback)
}

func (o *Orchestrator) publishState(sess *LessonSession, evt dsp.ChordEvent, feedback string) {
	if o.publisher == nil {
		return
	}
	o.publisher(o.buildState(sess, evt, feedback))
}

// SetMode labels snapshots with the transport in use ("livekit" or "local").
func (o *Orchestrator) SetMode(mode string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if mode != "" {
		o.mode = mode
	}
}

// buildState assembles a complete, self-describing snapshot of a session.
// It is the single place the UI gets its truth from: curriculum position,
// chord shape, what was heard, the coaching line, the running score and the
// measured latency all come from here, so the browser holds no second copy
// that could drift.
func (o *Orchestrator) buildState(sess *LessonSession, evt dsp.ChordEvent, feedback string) dsp.UIStateUpdate {
	activeTarget := sess.ActiveTarget()
	sess.mu.Lock()
	tr := sess.LastTransition
	step := sess.CurrentStep
	streak := sess.SuccessStreak
	idx := sess.CurriculumIdx
	stats := dsp.SessionStats{
		Strums:            sess.TotalStrums,
		Clean:             sess.TotalCorrect,
		SecondsPracticing: int(time.Since(sess.StartedAt).Seconds()),
	}
	if sess.TotalStrums > 0 {
		stats.Accuracy = round2(float64(sess.TotalCorrect) / float64(sess.TotalStrums) * 100)
	}
	if len(sess.MistakeLog) > 0 {
		stats.Mistakes = make(map[string]int, len(sess.MistakeLog))
		for k, v := range sess.MistakeLog {
			stats.Mistakes[string(k)] = v
		}
	}
	lastCue := sess.LastCue
	tuning := dsp.TuningInfo{OffsetCents: round2(sess.TuningOffsetCents), Calibrated: sess.TuningCalibrated}
	sess.mu.Unlock()
	if feedback == "" && lastCue != nil {
		// The line the student last heard is the line the screen shows until the
		// next one replaces it.
		feedback = lastCue.Text
	}

	if tr != nil {
		stats.LastTransitionMs = tr.LastMs
		stats.BestTransitionMs = tr.BestMs
	}

	var anchors []dsp.AnchorFinger
	if step.Exercise == ExerciseTransition {
		anchors = DeriveAnchorFrets(step.TargetChord, step.SecondChord)
	}
	targetDef := ChordByName(activeTarget)
	var targetFrets []int
	var mutedStrings []int
	if targetDef != nil {
		targetFrets = append([]int(nil), targetDef.OpenStringFingering...)
		mutedStrings = append([]int(nil), targetDef.MutedStrings...)
	}

	latencyStats := o.latency.Snapshot()
	seq := o.uiSeq.Add(1)
	o.mu.Lock()
	mode := o.mode
	o.mu.Unlock()

	update := dsp.UIStateUpdate{
		Version:      dsp.ChordEventVersion,
		EventID:      fmt.Sprintf("ui_%d", seq),
		Event:        "lesson_state_update",
		SessionID:    sess.SessionID,
		Mode:         mode,
		SpeechActive: sess.SpeechActive,
		Step: &dsp.StepInfo{
			ID:            step.ID,
			Index:         idx,
			Total:         len(V1Curriculum),
			Name:          step.Name,
			Exercise:      string(step.Exercise),
			TargetChord:   step.TargetChord,
			SecondChord:   step.SecondChord,
			RepsToAdvance: step.RepsToAdvance,
		},
		TargetChord:           activeTarget,
		TargetFrets:           targetFrets,
		CurrentStreak:         streak,
		FeedbackText:          feedback,
		StringStatus:          make([]string, 6),
		Transition:            tr,
		AnchorFingers:         anchors,
		ExperimentalPerString: o.PerStringDiagnostics(),
		DetectedChord:         evt.DetectedChord,
		Confidence:            evt.Confidence,
		RunnerUpChord:         evt.RunnerUpChord,
		RunnerUpScore:         evt.RunnerUpScore,
		Chroma:                evt.Chroma,
		Inversion:             evt.Inversion,
		BassNote:              evt.BassNote,
		Coach:                 lastCue,
		Stats:                 &stats,
		Latency:               &latencyStats,
		Tuning:                &tuning,
		Complete:              idx == len(V1Curriculum)-1 && streak >= step.RepsToAdvance,
	}
	for i := 0; i < 6; i++ {
		if containsInt(mutedStrings, i) {
			update.StringStatus[i] = "muted"
		} else {
			update.StringStatus[i] = "ok"
		}
	}
	if update.ExperimentalPerString {
		mutedIssues, buzzIssues := diagnoseStrings(evt, targetDef)
		for _, mutedIdx := range mutedIssues {
			if mutedIdx >= 0 && mutedIdx < 6 {
				update.StringStatus[mutedIdx] = "muted"
			}
		}
		for _, buzzIdx := range buzzIssues {
			if buzzIdx >= 0 && buzzIdx < 6 {
				update.StringStatus[buzzIdx] = "buzz"
			}
		}
	}
	return update
}

// Snapshot returns the current state of a session without processing a strum.
func (o *Orchestrator) Snapshot(sessionID string) dsp.UIStateUpdate {
	sess := o.GetOrCreateSession(sessionID)
	return o.buildState(sess, dsp.ChordEvent{}, "")
}

// HandleChordEventSync processes one strum and returns the resulting snapshot.
// The local HTTP API uses it so a single request carries both the decision and
// the new screen state; the LiveKit path keeps the fire-and-forget variant.
func (o *Orchestrator) HandleChordEventSync(sessionID string, evt dsp.ChordEvent) dsp.UIStateUpdate {
	start := time.Now()
	done := make(chan struct{})
	select {
	case o.fastCh <- fastTask{kind: fastChord, sessionID: sessionID, evt: evt, done: done}:
	case <-o.ctx.Done():
		return o.Snapshot(sessionID)
	}
	select {
	case <-done:
	case <-o.ctx.Done():
	}
	o.latency.Record(float64(time.Since(start).Microseconds()) / 1000.0)
	// Rebuild from the session plus this strum so the response carries what was
	// heard (detection, chroma, the cue) and not just the standing lesson state.
	return o.buildState(o.GetOrCreateSession(sessionID), evt, "")
}

// Latency returns the current server-side decision latency statistics.
func (o *Orchestrator) Latency() dsp.LatencyStats {
	return o.latency.Snapshot()
}

func containsInt(slice []int, val int) bool {
	for _, v := range slice {
		if v == val {
			return true
		}
	}
	return false
}

func eventOnsetMs(evt dsp.ChordEvent) int64 {
	if evt.OnsetMs > 0 {
		return evt.OnsetMs
	}
	return evt.TimestampMs
}

// Per-string diagnostic thresholds (documented for real-guitar calibration):
const (
	// MinChordConfidenceForStringDiag suppresses per-string flags when the overall
	// chord match is weak, preventing false flags on noisy/uncertain frames.
	MinChordConfidenceForStringDiag = 0.55
	// MinActiveStringEnergy requires at least one expected string to carry meaningful
	// fundamental energy before judging any other string as muted.
	MinActiveStringEnergy = 0.01
	// MutedRelativeEnergyRatio flags a string as muted when its fundamental band energy
	// is below this fraction of the strongest active string in the chord.
	MutedRelativeEnergyRatio = 0.12
	// MutedAbsEnergyThreshold also requires absolute normalized band energy to be low
	// so loud strings in balanced chords are never falsely marked muted.
	MutedAbsEnergyThreshold = 0.015
	// BuzzHarmonicRatioThreshold flags fret buzz when harmonic-to-broadband energy ratio
	// drops below this value (excessive inharmonic rattle between harmonics).
	BuzzHarmonicRatioThreshold = 0.25
	// BuzzBroadbandThreshold requires broadband energy in the string's band to exceed
	// this floor before flagging buzz (quiet strings with weak evidence emit no flag).
	BuzzBroadbandThreshold = 0.08
)

// diagnoseStrings evaluates per-string raw spectral measurements against the target
// chord fingering. If evidence is weak or missing, it emits no flags.
func diagnoseStrings(evt dsp.ChordEvent, def *ChordDef) (muted []int, buzzing []int) {
	if def == nil || evt.DetectedChord == "" || evt.Confidence < MinChordConfidenceForStringDiag {
		return nil, nil
	}
	if len(evt.StringBandEnergy) != 6 || len(evt.StringBuzzRatio) != 6 || len(evt.StringBroadbandEnergy) != 6 {
		return nil, nil
	}
	if len(def.OpenStringFingering) != 6 {
		return nil, nil
	}

	var maxActiveEnergy float64
	var totalSoundingEnergy float64
	for i := 0; i < 6; i++ {
		if def.OpenStringFingering[i] < 0 {
			continue
		}
		totalSoundingEnergy += evt.StringBandEnergy[i]
		if evt.StringBandEnergy[i] > maxActiveEnergy {
			maxActiveEnergy = evt.StringBandEnergy[i]
		}
	}
	if maxActiveEnergy < MinActiveStringEnergy || totalSoundingEnergy <= 0 {
		return nil, nil
	}

	for i := 0; i < 6; i++ {
		if def.OpenStringFingering[i] < 0 {
			continue // intentionally muted in this chord shape
		}
		bandE := evt.StringBandEnergy[i]
		buzzR := evt.StringBuzzRatio[i]
		bbE := evt.StringBroadbandEnergy[i]

		isMuted := false
		if p5, ok := chordStringBaselineP5(def.Name, i); ok {
			isMuted = (bandE / totalSoundingEnergy) < p5
		} else {
			isMuted = bandE < MutedRelativeEnergyRatio*maxActiveEnergy && bandE < MutedAbsEnergyThreshold
		}
		if isMuted {
			muted = append(muted, i)
			continue
		}
		if buzzR > 0 && buzzR < BuzzHarmonicRatioThreshold && bbE >= BuzzBroadbandThreshold && bandE >= MinActiveStringEnergy {
			buzzing = append(buzzing, i)
		}
	}
	return muted, buzzing
}

func stringIndexToName(idx int) string {
	names := []string{"low E", "A", "D", "G", "B", "high e"}
	if idx >= 0 && idx < len(names) {
		return names[idx]
	}
	return "unknown"
}

func displayName(chordName string) string {
	if def := ChordByName(chordName); def != nil {
		return def.DisplayName
	}
	return strings.ReplaceAll(chordName, "_", " ")
}

func formatMistakes(m map[MistakeType]int) string {
	parts := make([]string, 0, len(m))
	for k, v := range m {
		parts = append(parts, fmt.Sprintf("%s×%d", k, v))
	}
	return strings.Join(parts, ", ")
}

// isStrumPerformanceInquiry detects if the student is asking about their physical playing,
// a strum they just executed, or real-time feedback (e.g. "how did that sound?", "what was that chord?").
func isStrumPerformanceInquiry(text string) bool {
	q := strings.ToLower(text)
	indicators := []string{
		"sound like", "sounded like", "what was that", "how was that", "was that clean",
		"did i play", "what chord did i", "how did i sound", "was that right",
		"am i doing it right", "did that sound", "my strum", "was that a",
	}
	for _, ind := range indicators {
		if strings.Contains(q, ind) {
			return true
		}
	}
	return false
}

// isGuitarTheoryOrKnowledgeQuestion detects if the student is asking a conceptual,
// anatomical, or music-theory question about the guitar (e.g. "what is a fretboard?", "difference between note and chord").
func isGuitarTheoryOrKnowledgeQuestion(text string) bool {
	q := strings.ToLower(text)
	indicators := []string{
		"what is", "what are", "what's a", "what is a", "difference between",
		"explain", "why is", "how does", "tell me about", "meaning of",
		"fretboard", "fingerboard", "fret", "frets", "chord", "chords",
		"note", "notes", "tuning", "tune", "capo", "strum", "strumming",
		"pick", "plectrum", "action", "intonation", "scale", "scales",
		"inversion", "major", "minor", "triad", "barre", "bridge", "nut",
		"headstock", "octave", "interval", "tab", "tablature",
	}
	// Needs at least one conceptual indicator OR explicit guitar term
	guitarTerms := []string{
		"fretboard", "fingerboard", "capo", "tuning", "tablature",
		"barre", "headstock", "bridge", "nut", "intonation", "fret", "frets",
	}
	for _, gt := range guitarTerms {
		if strings.Contains(q, gt) {
			return true
		}
	}
	for _, ind := range indicators {
		if strings.Contains(q, ind) {
			// If it contains a guitar/music concept keyword, treat as theory question
			if strings.Contains(q, "guitar") || strings.Contains(q, "chord") ||
				strings.Contains(q, "note") || strings.Contains(q, "string") ||
				strings.Contains(q, "music") || strings.Contains(q, "play") {
				return true
			}
		}
	}
	return false
}

// extractRequestedChord inspects speech for explicit chord requests (e.g. "show me G major", "switch to A minor", "let's do C major").
func extractRequestedChord(text string) string {
	q := strings.ToLower(text)
	chords := []struct {
		patterns []string
		chordID  string
	}{
		{[]string{"e minor", "e minor chord", "em chord", "em"}, "E_Minor"},
		{[]string{"a minor", "a minor chord", "am chord", "am"}, "A_Minor"},
		{[]string{"c major", "c major chord", "c chord"}, "C_Major"},
		{[]string{"g major", "g major chord", "g chord"}, "G_Major"},
		{[]string{"d major", "d major chord", "d chord"}, "D_Major"},
		{[]string{"e major", "e major chord", "e chord"}, "E_Major"},
		{[]string{"a major", "a major chord", "a chord"}, "A_Major"},
		{[]string{"d minor", "d minor chord", "dm chord", "dm"}, "D_Minor"},
	}

	for _, c := range chords {
		for _, pat := range c.patterns {
			if strings.Contains(q, pat) {
				return c.chordID
			}
		}
	}
	return ""
}

// isAdvanceIntent detects explicit student requests to advance to the next chord or skip forward.
func isAdvanceIntent(text string) bool {
	q := strings.ToLower(text)
	triggers := []string{
		"next chord",
		"next one",
		"move on",
		"let's move on",
		"lets move on",
		"skip this",
		"skip chord",
		"i'm done",
		"im done",
		"go to the next",
		"what's next",
		"what is next",
	}
	for _, t := range triggers {
		if strings.Contains(q, t) {
			return true
		}
	}
	return false
}

// formatTransitionCoaching produces one short spoken line coaching the measured switch time.
func formatTransitionCoaching(tr *dsp.TransitionStats, nextDisplay string) string {
	secs := float64(tr.LastMs) / 1000.0
	var cue string
	switch {
	case tr.Attempts > 1 && tr.LastMs <= tr.BestMs:
		cue = fmt.Sprintf("%.1fs switch, new best!", secs)
	case tr.LastMs > 2500:
		cue = fmt.Sprintf("%.1fs switch — move fingers together.", secs)
	default:
		cue = fmt.Sprintf("%.1fs switch.", secs)
	}
	if nextDisplay != "" {
		return fmt.Sprintf("%s Now switch to %s.", cue, nextDisplay)
	}
	return cue
}
