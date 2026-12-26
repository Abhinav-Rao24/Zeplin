package transport

import (
	"context"
	"fmt"
	"log"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Abhinav-Rao24/Zeplin/brain"
	"github.com/Abhinav-Rao24/Zeplin/dsp"
	"github.com/Abhinav-Rao24/Zeplin/lessons"
	"github.com/Abhinav-Rao24/Zeplin/stt"
	"github.com/Abhinav-Rao24/Zeplin/tts"
	"github.com/Abhinav-Rao24/Zeplin/voicegate"
	"github.com/aflyingHusky/go-webrtcvad"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/pion/opus"
	"github.com/pion/webrtc/v4"
	pionmedia "github.com/pion/webrtc/v4/pkg/media"
)

var stopWords = map[string]bool{
	"i": true, "me": true, "my": true, "we": true, "our": true, "you": true, "your": true,
	"he": true, "she": true, "it": true, "they": true, "what": true, "who": true, "which": true,
	"is": true, "am": true, "are": true, "was": true, "were": true, "be": true, "been": true,
	"have": true, "has": true, "had": true, "do": true, "does": true, "did": true,
	"a": true, "an": true, "the": true, "and": true, "but": true, "if": true, "or": true,
	"as": true, "until": true, "while": true, "of": true, "at": true, "by": true, "for": true,
	"with": true, "about": true, "against": true, "between": true, "into": true, "through": true,
	"during": true, "before": true, "after": true, "above": true, "below": true, "to": true,
	"from": true, "up": true, "down": true, "in": true, "out": true, "on": true, "off": true,
	"over": true, "under": true, "again": true, "further": true, "then": true, "once": true,
	"here": true, "there": true, "when": true, "where": true, "why": true, "how": true,
	"all": true, "any": true, "both": true, "each": true, "few": true, "more": true,
	"most": true, "other": true, "some": true, "such": true, "no": true, "nor": true,
	"not": true, "only": true, "own": true, "same": true, "so": true, "than": true,
	"too": true, "very": true, "can": true, "will": true, "just": true, "should": true,
	"now": true, "that": true, "this": true,
}

// isAcousticEcho evaluates whether candidate is an acoustic bleed/echo of recent TTS speech.
// It ignores universal stop words ("can", "you", "hear", "me") to avoid dropping legitimate
// user questions while accurately catching multi-word phrases or content bleed from laptop speakers.
func isAcousticEcho(candidate, reference string) bool {
	candNorm := normalizeUtterance(candidate)
	refNorm := normalizeUtterance(reference)
	if candNorm == "" || refNorm == "" {
		return false
	}

	candWords := strings.Fields(candNorm)
	if len(candWords) == 0 {
		return false
	}

	// 1. Verbatim multi-word phrase matching (>= 4 words)
	if len(candWords) >= 4 && strings.Contains(refNorm, candNorm) {
		return true
	}

	// 2. Content word overlap (ignoring stop words)
	var candContent []string
	for _, w := range candWords {
		clean := strings.Trim(w, "!?,.:;\"'")
		if len(clean) >= 2 && !stopWords[clean] {
			candContent = append(candContent, clean)
		}
	}

	// Conversational questions made of stop words ("can you hear me", "who are you")
	// are human speech and must NEVER be flagged as echo.
	if len(candContent) == 0 {
		return false
	}

	refWords := strings.Fields(refNorm)
	refContentSet := make(map[string]bool)
	for _, w := range refWords {
		clean := strings.Trim(w, "!?,.:;\"'")
		if len(clean) >= 2 && !stopWords[clean] {
			refContentSet[clean] = true
		}
	}

	matches := 0
	for _, w := range candContent {
		if refContentSet[w] {
			matches++
		}
	}

	// Require at least 2 distinct content words to match AND >= 60% overlap
	if matches < 2 {
		return false
	}
	return float64(matches)/float64(len(candContent)) >= 0.60
}

// normalizeUtterance cleans punctuation, symbols, and whitespace for transcript comparison.
func normalizeUtterance(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.TrimRight(s, "?!.,:; ")
}

// isStaleOrPrefix determines whether an incoming STT transcript is identical to or an
// incomplete prefix/substring of an already finalized turn utterance.
// turnTiming records the three instants that make up a spoken turn, so the
// latency claim can be checked against a real run instead of an estimate.
type turnTiming struct {
	dispatchedAt time.Time
	firstTokenAt time.Time
	firstAudioAt time.Time
}

var turnTimings sync.Map // sessionID -> *turnTiming

// isRepeatUtterance reports whether two finals are the same question heard
// twice. Deepgram re-finalises the tail of an utterance as the speaker keeps
// talking, so the second final is often a suffix of the first rather than a
// prefix: neither "does it prefix" nor exact equality catches that. Token-set
// overlap does, in both directions.
func isRepeatUtterance(candidate, previous string) bool {
	cand := normalizeUtterance(candidate)
	prev := normalizeUtterance(previous)
	if cand == "" || prev == "" {
		return false
	}
	if cand == prev || strings.Contains(prev, cand) || strings.Contains(cand, prev) {
		return true
	}
	a := strings.Fields(cand)
	b := strings.Fields(prev)
	if len(a) < 2 || len(b) < 2 {
		return false
	}
	seen := make(map[string]bool, len(a))
	for _, w := range a {
		seen[w] = true
	}
	shared := 0
	for _, w := range b {
		if seen[w] {
			shared++
		}
	}
	union := len(a) + len(b) - shared
	if union == 0 {
		return false
	}
	return float64(shared)/float64(union) >= 0.6
}

func isStaleOrPrefix(candidate, finalized string) bool {
	cand := normalizeUtterance(candidate)
	fin := normalizeUtterance(finalized)
	if cand == "" || fin == "" {
		return false
	}
	return cand == fin || strings.HasPrefix(fin, cand)
}

// ConnectLiveKit establishes a connection to a LiveKit room, hooks up the STT writer per
// participant, and publishes the agent's outbound voice track with Deepgram TTS streaming.
func ConnectLiveKit(url, apiKey, apiSecret, deepgramAPIKey string, brainInstance *brain.Brain, ttsEngine *tts.DeepgramStreamTTS, orchestrators ...*lessons.Orchestrator) (*lksdk.Room, error) {
	ctx, cancel := context.WithCancel(context.Background())

	var orch *lessons.Orchestrator
	if len(orchestrators) > 0 {
		orch = orchestrators[0]
	}

	// interruptChan signals the pacing loop to drain the TTS audio queue during a barge-in.
	interruptChan := make(chan struct{}, 1)

	// Typed agent state machine. Replaces the old pair of isBrainActive / isPacingActive
	// atomic.Bool flags with a single, explicitly-typed state for clearer reasoning.
	//   StateListening â†’ StateThinking â†’ StateSpeaking â†’ StateListening
	sm := &AgentStateMachine{}

	telemetryRegistry := NewTelemetryRegistry()
	if ttsEngine != nil {
		ttsEngine.OnAudioFrame = func() {
			telemetryRegistry.RecordFirstAudioFrame()
		}
		ttsEngine.OnFlushed = func() {
			if ttsEngine.QueueLen() == 0 && sm.Is(StateSpeaking) {
				transitionToListening(sm, telemetryRegistry)
			}
		}
	}

	// Interrupt function to immediately halt active TTS playback and Groq inference
	gates := voicegate.Default()

	triggerInterrupt := func(targetSession string) {
		if sm.Is(StateListening) {
			return
		}

		log.Printf("[Barge-In] Interruption triggered for %s! Agent state: %s", targetSession, sm.Get())

		// 1. Send Clear to Deepgram TTS to stop current audio generation.
		if ttsEngine != nil {
			ttsEngine.Clear()
		}

		// 2. Cancel the active Groq streaming turn.
		if brainInstance != nil {
			brainInstance.Interrupt(targetSession)
		}

		// 3. Signal the pacing loop to drain any unplayed audio frames.
		select {
		case interruptChan <- struct{}{}:
		default:
		}
	}

	if orch != nil {
		orch.SetInterruptHandler(triggerInterrupt)
		orch.SetStateChecker(sm)
	}

	roomCB := &lksdk.RoomCallback{
		ParticipantCallback: lksdk.ParticipantCallback{
			OnTrackSubscribed: func(track *webrtc.TrackRemote, pub *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
				if track.Kind() == webrtc.RTPCodecTypeAudio {
					sessionID := rp.Identity()
					log.Printf("Audio track subscribed from %s", sessionID)
					if orch != nil {
						orch.StartSession(sessionID)
					}

					localInterrupt := func() {
						triggerInterrupt(sessionID)
					}

					var (
						transcriptMu       sync.Mutex
						lastVoiceAt        time.Time
						lastFinalAt        time.Time
						inFlightText       string
						turnInFlight       bool
						speechSegmentStart time.Time
						sustainedVoiceMs   int
						interimTimer       *time.Timer
						hardLimitTimer     *time.Timer
						pendingText        string
						sttSpeechMs        int
						activeTurnID       uint64
						lastFinalizedText  string
					)

					finalizeAndDispatchTurn := func(text string) {
						text = strings.TrimSpace(text)
						if text == "" {
							return
						}

						// 1. Explicitly stop and reset all timers on finalization
						if interimTimer != nil {
							interimTimer.Stop()
							interimTimer = nil
						}
						if hardLimitTimer != nil {
							hardLimitTimer.Stop()
							hardLimitTimer = nil
						}
						pendingText = ""

						// 2. Utterance Deduplication:
						// If text matches or prefixes what was already finalized, discard immediately.
						if isStaleOrPrefix(text, lastFinalizedText) {
							log.Printf("[STT Guard] Discarding duplicate/trailing STT packet for already finalized turn: %q (already finalized: %q)", text, lastFinalizedText)
							return
						}

						// 2b. One question is one turn. Deepgram keeps finalising the
						// tail of the same utterance, and every final used to start its
						// own brain turn: that is how one question produced three
						// answers. A final that repeats the last dispatched question,
						// or the one still being answered, is dropped.
						if !lastFinalAt.IsZero() && time.Since(lastFinalAt) < 10*time.Second {
							if isRepeatUtterance(text, lastFinalizedText) ||
								(turnInFlight && isRepeatUtterance(text, inFlightText)) {
								log.Printf("[STT Guard] Repeated final inside %s, not a new turn: %q (previous: %q)",
									time.Since(lastFinalAt).Round(100*time.Millisecond), text, lastFinalizedText)
								return
							}
						}

						// 3. Acoustic Echo Guard: If the text is acoustic echo of what was recently spoken or being spoken, drop it!
						var recentSpoken string
						if ttsEngine != nil {
							recentSpoken = ttsEngine.RecentSpokenText()
						}
						if isAcousticEcho(text, recentSpoken) {
							log.Printf("[Echo Guard] Discarding turn dispatch (acoustic echo of recent speech): %q", text)
							return
						}

						activeTurnID++
						thisTurnID := activeTurnID
						lastFinalizedText = text
						lastFinalAt = time.Now()
						inFlightText = text
						turnInFlight = true

						if sm.Is(StateSpeaking) || sm.Is(StateThinking) {
							localInterrupt()
						}
						timing := &turnTiming{dispatchedAt: time.Now()}
						turnTimings.Store(sessionID, timing)
						go func(t string, tID uint64) {
							telemetryRegistry.SetActiveSession(sessionID)
							telemetryRegistry.Get(sessionID).StartThinking()
							sm.Set(StateThinking)
							log.Printf("[Brain] Turn started (TurnID=%d) for session %s: %q", tID, sessionID, t)

							// The 60 ms gate exists so stray tokens from an interrupted
							// answer hit the clearing gate before the new turn opens the
							// queue again. It is dead time when nothing was interrupted,
							// which is the common case, so it is paid only then.
							if ttsEngine != nil {
								if ttsEngine.QueueLen() > 0 || !ttsEngine.IsFlushed() {
									time.Sleep(60 * time.Millisecond)
								}
								ttsEngine.StartNewTurn()
							}

							if orch != nil {
								orch.HandleSpeech(context.Background(), sessionID, t)
							} else if brainInstance != nil {
								if err := brainInstance.ProcessTurn(context.Background(), sessionID, t); err != nil {
									log.Printf("Error processing turn for session %s: %v", sessionID, err)
								}
							}

							if sm.Is(StateThinking) {
								sm.Set(StateListening)
							}
							// The turn is over: coaching may speak again, and a new
							// final may open a new turn.
							transcriptMu.Lock()
							turnInFlight = false
							transcriptMu.Unlock()
							if orch != nil {
								orch.SetVerifiedTurn(sessionID, false)
							}
							log.Printf("[Brain] Turn ended (TurnID=%d). Agent state: %s", tID, sm.Get())
						}(text, thisTurnID)
					}

					// Instantiate STT engine per participant.
					sttEngine, err := stt.NewDeepgramStreamSTT(deepgramAPIKey, func(transcript string, isFinal bool, confidence float64) {
						transcript = strings.TrimSpace(transcript)
						if transcript == "" {
							return
						}

						transcriptMu.Lock()
						defer transcriptMu.Unlock()

						// Voice gates: a strum must never become a transcript, a
						// partial must never become a turn, and a low-confidence
						// final must never interrupt the agent.
						sinceChord := time.Duration(-1)
						talkHeld := false
						if orch != nil {
							sinceChord = orch.SinceChordOnset(sessionID)
							talkHeld = orch.TalkActive(sessionID)
						}
						var recentSpeech []string
						if ttsEngine != nil {
							recentSpeech = splitRecentSpeech(ttsEngine.RecentSpokenText())
						}
						accept, barge := gates.Accept(voicegate.Transcript{
							Transcript:             transcript,
							RecentSpeech:           recentSpeech,
							AgentSpeaking:          sm.Is(StateSpeaking),
							SustainedVoice:         sustainedVoiceMs >= gates.SpeechHoldMs,
							SpeechStartedAt:        speechSegmentStart,
							AgentStartedSpeakingAt: sm.SpeakingSince(),
							IsFinal:                isFinal,
							Confidence:             confidence,
							DurationMs:             sttSpeechMs,
							TalkHeld:               talkHeld,
							PushToTalk:             gates.PushToTalkDefault,
							AgentBusy:              sm.IsSpeakingOrThinking(),
							SinceChordOnset:        sinceChord,
						})
						echo := gates.Echo(transcript, recentSpeech)
						log.Printf("[VoiceGate] decision=%s final=%t conf=%.2f dur=%dms echo=%.2f agentSpeaking=%t sustained=%dms sinceChord=%v talk=%t: %q",
							map[bool]string{true: "accept", false: "drop"}[accept], isFinal, confidence,
							sttSpeechMs, echo.Similarity, sm.Is(StateSpeaking), sustainedVoiceMs, sinceChord, talkHeld, transcript)
						if barge {
							log.Printf("[Barge-In] Verified %s transcript (conf=%.2f, echo=%.2f) interrupting: %q",
								map[bool]string{true: "final", false: "push-to-talk"}[isFinal], confidence, echo.Similarity, transcript)
							localInterrupt()
							sm.Set(StateListening)
							if orch != nil {
								orch.SetVerifiedTurn(sessionID, true)
							}
						}
						if !accept {
							return
						}
						if isFinal && orch != nil {
							orch.SetVerifiedTurn(sessionID, confidence >= gates.BargeInMinConfidence)
						}

						// 1. Utterance Deduplication:
						// If this transcript corresponds to the already finalized utterance,
						// DISCARD IT IMMEDIATELY. This completely stops Deepgram's delayed
						// isFinal:true packets from triggering duplicate responses!
						if isStaleOrPrefix(transcript, lastFinalizedText) {
							return
						}

						// If previous turn's audio finished or was flushed, cleanly revert to Listening
						if sm.Is(StateSpeaking) && ttsEngine != nil && ttsEngine.QueueLen() == 0 && ttsEngine.IsFlushed() {
							transitionToListening(sm, telemetryRegistry)
						}

						// Check acoustic echo against recent TTS
						var recentSpoken string
						if ttsEngine != nil {
							recentSpoken = ttsEngine.RecentSpokenText()
						}
						isEcho := isAcousticEcho(transcript, recentSpoken)

						// 2. Final Utterance Handling (MUST NOT DROP unless acoustic echo):
						// When isFinal: true arrives, the user completed their sentence.
						if isFinal {
							if isEcho {
								log.Printf("[Echo Guard] Dropped final STT (acoustic echo): %q", transcript)
								return
							}
							if sm.Is(StateSpeaking) {
								log.Printf("[Barge-In] Turn completion arrived while speaking; interrupting agent: %q", transcript)
								localInterrupt()
								sm.Set(StateListening)
							}
							finalizeAndDispatchTurn(transcript)
							return
						}

						// Interim transcripts no longer interrupt anything on their
						// own: barge-in is decided by the gates above, which require
						// push-to-talk or a confident final.

						// 4. Decoupled 250ms Text Stability Timer:
						// Tracks transcript text ONLY. If words have not changed from pendingText, let the timer keep ticking down.
						// 250 ms, not 750: this is the speculative start. Waiting for a
						// final costs the whole endpointing window on top of the model's
						// own latency; starting on a partial that has stopped changing
						// begins the reply while he is still finishing the sentence.
						if transcript == pendingText && interimTimer != nil {
							return
						}

						pendingText = transcript
						if interimTimer != nil {
							interimTimer.Stop()
						}
						interimTimer = time.AfterFunc(250*time.Millisecond, func() {
							transcriptMu.Lock()
							textToFire := pendingText
							pendingText = ""
							interimTimer = nil
							if hardLimitTimer != nil {
								hardLimitTimer.Stop()
								hardLimitTimer = nil
							}
							transcriptMu.Unlock()

							// A partial may only open a turn when it clears the same
							// gates a final would: a strum must not become a question,
							// and echo of the agent's own voice must not either.
							speculativeOK := true
							if orch != nil {
								sinceChord := orch.SinceChordOnset(sessionID)
								if sinceChord >= 0 && sinceChord < time.Duration(gates.ChordOnsetSuppressMs)*time.Millisecond {
									speculativeOK = false
								}
							}
							if ttsEngine != nil && isAcousticEcho(textToFire, ttsEngine.RecentSpokenText()) {
								speculativeOK = false
							}
							if textToFire != "" && speculativeOK && !isStaleOrPrefix(textToFire, lastFinalizedText) {
								log.Printf("[STT Stability Timer] Starting turn on a partial after 250ms stability: %q", textToFire)
								finalizeAndDispatchTurn(textToFire)
							}
						})

						// 5. Hard Fallback Ceiling (1.5-second absolute ceiling):
						// If any transcribed user text has existed for 1.5s, force the turn to finish immediately.
						if hardLimitTimer == nil {
							hardLimitTimer = time.AfterFunc(1500*time.Millisecond, func() {
								transcriptMu.Lock()
								textToFire := pendingText
								pendingText = ""
								if interimTimer != nil {
									interimTimer.Stop()
									interimTimer = nil
								}
								hardLimitTimer = nil
								transcriptMu.Unlock()

								if textToFire != "" && !isStaleOrPrefix(textToFire, lastFinalizedText) {
									log.Printf("[STT Hard Ceiling] Reached 1.5s absolute ceiling, forcing turn: %q", textToFire)
									finalizeAndDispatchTurn(textToFire)
								}
							})
						}
					})
					if err != nil {
						log.Printf("Error creating STT engine for %s: %v", sessionID, err)
						return
					}

					// Initialize Opus decoder configured to output 16 kHz mono directly.
					dec, err := opus.NewDecoderWithOutput(16000, 1)
					if err != nil {
						log.Printf("Error creating Opus decoder: %v", err)
						sttEngine.Close()
						return
					}

					// Initialize local WebRTC VAD in Mode 3 (very aggressive) to reject stationary
					// ambient noise (fans, coolers, air conditioning, room reverberation).
					vad, err := webrtcvad.New()
					if err != nil {
						log.Printf("Error creating local VAD: %v", err)
						sttEngine.Close()
						return
					}
					if err := vad.SetMode(3); err != nil {
						log.Printf("Error setting VAD mode: %v", err)
					}

					pcm16Buf := make([]int16, 1920) // up to 120ms at 16kHz mono
					var vadBuffer []byte
					consecutivePositive := 0
					packetCount := 0

					// Dynamic rolling noise floor baseline (RMS_floor)
					// Initializes around typical quiet ambient room level (150).
					// Tracks stationary background noise (coolers, fans, AC) during non-speech intervals using EMA.
					rmsFloor := 150.0
					const emaAlpha = 0.05 // Exponential Moving Average smoothing factor (~1s time constant)

					// RTP read loop: decodes Opus directly to 16kHz PCM → sends to Deepgram STT & WebRTC VAD.
					go func() {
						defer func() {
							if r := recover(); r != nil {
								log.Printf("[Audio] Recovered from track read panic during unsubscription: %v", r)
							}
						}()
						defer sttEngine.Close()

						for {
							rtpPacket, _, err := track.ReadRTP()
							if err != nil {
								log.Printf("Track read error or closed: %v", err)
								return
							}

							if len(rtpPacket.Payload) == 0 {
								continue
							}

							packetCount++
							sampleCount, err := dec.DecodeToInt16(rtpPacket.Payload, pcm16Buf)
							if err != nil {
								log.Printf("[Audio] Opus decode error (packet %d): %v", packetCount, err)
								continue
							}
							if sampleCount == 0 {
								continue
							}

							// Compute RMS energy of decoded frame
							var sumSq int64
							for i := 0; i < sampleCount; i++ {
								s := int64(pcm16Buf[i])
								sumSq += s * s
							}
							rms := int(math.Sqrt(float64(sumSq) / float64(sampleCount)))

							if packetCount == 1 || packetCount%100 == 0 || (rms > 250 && packetCount%20 == 0) {
								log.Printf("[Audio] Packet %d from %s: payload=%dB, samples=%d, RMS=%d (Floor=%.1f)",
									packetCount, sessionID, len(rtpPacket.Payload), sampleCount, rms, rmsFloor)
							}

							// Convert int16 samples to raw 16kHz little-endian bytes
							pcm16Bytes := make([]byte, sampleCount*2)
							for i := 0; i < sampleCount; i++ {
								s := pcm16Buf[i]
								pcm16Bytes[2*i] = byte(s & 0xff)
								pcm16Bytes[2*i+1] = byte(s >> 8)
							}

							// 1. Feed exact 640-byte (20 ms at 16kHz) chunks to WebRTC VAD
							vadBuffer = append(vadBuffer, pcm16Bytes...)
							for len(vadBuffer) >= 640 {
								chunk := vadBuffer[:640]
								vadBuffer = vadBuffer[640:]

								activeVoice, err := vad.Process(16000, chunk)
								if err != nil {
									log.Printf("VAD process error: %v", err)
									continue
								}

								isSpeaking := sm.Is(StateSpeaking)

								// ── Update Rolling Noise Floor Baseline (RMS_floor) ──────────────
								// Update baseline only when WebRTC VAD indicates silence/non-speech.
								// In quiet/fan-only intervals, rmsFloor adapts dynamically to the ambient environment.
								if !activeVoice {
									rmsFloor = (1.0-emaAlpha)*rmsFloor + emaAlpha*float64(rms)
									if rmsFloor < 50.0 {
										rmsFloor = 50.0
									}
								}

								// ── Layer 1 Noise Gate: Dynamic SNR Thresholding ─────────────────
								// Speech must clear the rolling ambient noise floor by a healthy SNR margin:
								// When listening: 2.5x ambient noise floor (minimum 250 RMS)
								// When speaking:  3.5x ambient noise floor (minimum 450 RMS) to prevent self-interruption
								minRms := int(rmsFloor * 2.5)
								if minRms < gates.VADMinRMS {
									minRms = gates.VADMinRMS
								}
								if isSpeaking {
									minRms = int(rmsFloor * 3.5)
									if minRms < gates.VADMinRMS {
										minRms = gates.VADMinRMS
									}
								}

								isRealVoice := activeVoice && rms >= minRms

								if isRealVoice {
									if consecutivePositive == 0 {
										speechSegmentStart = time.Now()
										sustainedVoiceMs = 0
									}
									lastVoiceAt = time.Now()
									consecutivePositive++
									sustainedVoiceMs += 20
									if consecutivePositive == 1 {
										log.Printf("[VAD] Voice detected from %s (RMS: %d, speaking: %t)", sessionID, rms, isSpeaking)
									}
									// Require sustained vocal energy (>= 3 frames / 60ms) before flagging speech active,
									// preventing brief guitar pick transients from prematurely suppressing chord detection.
									if orch != nil && gates.SpeechActive(consecutivePositive, 20) {
										orch.SetSpeechActive(sessionID, true)
									}

									// Layer 3 Barge-In Threshold:
									// When Speaking or Thinking: NEVER allow raw WebRTC VAD energy to barge in,
									// because speaker acoustic bleed directly trips raw VAD without echo cancellation.
									// Barge-in during speech is handled exclusively by confirmed STT words (barge-in guard above).
									// When Listening: 3 frames (60 ms) flags speech active.
									if !isSpeaking && !sm.Is(StateThinking) && gates.SpeechActive(consecutivePositive, 20) {
										// Local VAD confirmed speech starting during listening state.
									}
								} else {
									// Hangover: hold the segment open across the gaps
									// between words so a talking voice cannot leak
									// chord events between syllables.
									if !lastVoiceAt.IsZero() && time.Since(lastVoiceAt) >= time.Duration(gates.SpeechHangoverMs)*time.Millisecond {
										if orch != nil && consecutivePositive > 0 {
											orch.SetSpeechActive(sessionID, false)
										}
										consecutivePositive = 0
										sustainedVoiceMs = 0
									}
								}
							}

							// ── 2. Server-Side Audio Gating for STT ──────────────────────────────
							// Two conditions, both required. The voice window is the VAD's own
							// verdict: stream only while real voice was detected, plus a hangover
							// window so Deepgram's endpointing can finalise a word cleanly, which
							// keeps ambient room noise from reaching STT as a hallucinated turn.
							// The gate then applies the policy in voicegate: no speaker bleed
							// unless the energy is a deliberate barge-in, no speech that started
							// before the chord, and push-to-talk when the client uses it.
							inVoiceWindow := !lastVoiceAt.IsZero() && time.Since(lastVoiceAt) < 900*time.Millisecond
							sinceChord := time.Duration(-1)
							talkHeld := false
							if orch != nil {
								sinceChord = orch.SinceChordOnset(sessionID)
								talkHeld = orch.TalkActive(sessionID)
							}
							shouldSendToSTT := gates.SendToSTT(voicegate.Frame{
								RMS:             rms,
								VADActive:       inVoiceWindow,
								AgentSpeaking:   sm.Is(StateSpeaking),
								InEchoTail:      sm.TimeSinceSpoke() < 250*time.Millisecond,
								SinceChordOnset: sinceChord,
								TalkHeld:        talkHeld,
								PushToTalk:      gates.PushToTalkDefault,
							})

							if shouldSendToSTT {
								if _, err := sttEngine.Write(pcm16Bytes); err != nil {
									log.Printf("Error writing PCM to Deepgram: %v", err)
								}
								sttSpeechMs += 20
							} else if sttSpeechMs > 0 && sinceChord >= 0 && sinceChord < time.Duration(gates.ChordOnsetSuppressMs)*time.Millisecond {
								sttSpeechMs = 0
							}
						}
					}()
				}
			},
			OnTrackUnsubscribed: func(track *webrtc.TrackRemote, pub *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
				log.Printf("Track unsubscribed from %s", rp.Identity())
				if orch != nil {
					orch.CloseSession(rp.Identity())
				}
			},
		},
		OnDisconnected: func() {
			log.Println("Disconnected from LiveKit room. Stopping outbound TTS stream.")
			cancel()
		},
	}

	if orch != nil {
		AttachDataChannelHandler(roomCB, orch, WithTelemetryRegistry(telemetryRegistry))
	}

	roomName := strings.TrimSpace(os.Getenv("LIVEKIT_ROOM_NAME"))
	if roomName == "" {
		roomName = "voice-agent-room"
	}

	// Known environment issue, documented in docs/voice-path.md rather than
	// silenced: on WSL2 and dual-stack laptops pion gathers IPv6 host candidates
	// the browser cannot reach, ICE logs socket failures and connects only after
	// a slow fallback. The workaround is to give the container a routable IPv4
	// address or to run LiveKit on the host; the SDK entry point used here does
	// not expose a SettingEngine to pin network types.
	room, err := lksdk.ConnectToRoom(url, lksdk.ConnectInfo{
		APIKey:              apiKey,
		APISecret:           apiSecret,
		RoomName:            roomName,
		ParticipantIdentity: "zeplin-agent",
	}, roomCB)
	if err != nil {
		cancel()
		return nil, err
	}

	log.Printf("Connected to LiveKit room %s", room.Name())

	if orch != nil {
		orch.SetPublisher(func(update dsp.UIStateUpdate) {
			PublishDataChannelUpdate(room, update)
		})
		// Speech-window transitions ride their own event so the browser can
		// suppress chord events while the player is talking. Only transitions
		// are sent, never one per frame.
		orch.SetSpeechPublisher(func(sessionID string, active bool) {
			PublishDataChannelUpdate(room, dsp.UIStateUpdate{
				Version:      dsp.ChordEventVersion,
				Event:        "speech_window",
				SessionID:    sessionID,
				SpeechActive: active,
			})
		})
	}

	// Initialize the outbound audio track (PCMU / Î¼-law at 8 kHz mono).
	capability := webrtc.RTPCodecCapability{
		MimeType:  webrtc.MimeTypePCMU,
		ClockRate: 8000,
		Channels:  1,
	}
	outboundTrack, err := lksdk.NewLocalSampleTrack(capability)
	if err != nil {
		room.Disconnect()
		cancel()
		return nil, fmt.Errorf("failed to create outbound track: %w", err)
	}

	_, err = room.LocalParticipant.PublishTrack(outboundTrack, &lksdk.TrackPublicationOptions{
		Name: "agent-voice",
	})
	if err != nil {
		room.Disconnect()
		cancel()
		return nil, fmt.Errorf("failed to publish outbound track: %w", err)
	}
	log.Println("Agent outbound voice track published successfully.")

	// Wire brain callbacks to stream Groq tokens directly to the TTS pipeline.
	if brainInstance != nil {
		brainInstance.OnToken = func(ctx context.Context, sessionID string, token string) {
			telemetryRegistry.Get(sessionID).RecordFirstToken()
			if v, ok := turnTimings.Load(sessionID); ok {
				if timing, ok := v.(*turnTiming); ok && timing.firstTokenAt.IsZero() {
					timing.firstTokenAt = time.Now()
					log.Printf("[Latency] turn_start->first_token %dms (session %s)",
						timing.firstTokenAt.Sub(timing.dispatchedAt).Milliseconds(), sessionID)
				}
			}
			if ttsEngine != nil {
				if err := ttsEngine.Speak(token); err != nil {
					log.Printf("Error sending text token to TTS: %v", err)
				}
			}
		}
		brainInstance.OnFlush = func(ctx context.Context, sessionID string) {
			if ttsEngine != nil {
				if err := ttsEngine.Flush(); err != nil {
					log.Printf("Error flushing TTS: %v", err)
				}
			}
		}
		brainInstance.OnComplete = func(ctx context.Context, sessionID string, fullText string) {
			if orch != nil {
				orch.PublishFeedback(sessionID, fullText)
			}
		}
	}

	if ttsEngine == nil {
		log.Println("[LiveKit] TTS engine unavailable — outbound audio pacer disabled (UI-only feedback).")
		return room, nil
	}

	// Outbound audio pacer loop: pulls PCMU frames from the TTS engine and writes
	// them to the LiveKit track at exactly the right 20ms cadence.
	//
	// Design: We block on reading a frame from ttsEngine.AudioChan FIRST. This
	// guarantees that no frames are ever skipped or dropped due to microsecond
	// jitter in the network/generator. Once a frame is received, we write it
	// to the WebRTC track, record telemetry, and then pace outbound delivery using
	// a high-precision hybrid spin-yield loop locked to exact 20.00ms intervals.
	go func() {
		var nextFrameTime time.Time

		drainQueue := func() {
			nextFrameTime = time.Time{}
			for {
				select {
				case <-ttsEngine.AudioChan:
					// Drop unplayed frame.
				default:
					transitionToListening(sm, telemetryRegistry)
					log.Println("Pacing queue drained. Agent state: Listening")
					return
				}
			}
		}

		for {
			// Prioritize any pending barge-in before blocking on the next frame.
			select {
			case <-interruptChan:
				drainQueue()
				continue
			default:
			}

			select {
			case <-ctx.Done():
				return
			case <-interruptChan:
				drainQueue()
				continue
			case chunk, ok := <-ttsEngine.AudioChan:
				if !ok {
					if sm.Is(StateSpeaking) {
						transitionToListening(sm, telemetryRegistry)
					}
					return
				}

				// Deepgram delivers variable-sized audio blocks (often 320 bytes = 40ms).
				// Standard WebRTC frame size for 8kHz mono PCMU is exactly 160 bytes (20ms).
				// We slice chunks into 160-byte frames so every outbound packet is exact 20.00ms.
				const frameSize = 160

				for offset := 0; offset < len(chunk); offset += frameSize {
					end := offset + frameSize
					if end > len(chunk) {
						end = len(chunk)
					}
					frame := chunk[offset:end]

					// First frame of a turn transitions the agent to StateSpeaking.
					if !sm.Is(StateSpeaking) {
						sm.Set(StateSpeaking)
						// The instant that matters for "time to a spoken reply": the
						// first audio frame of this turn leaving for the browser.
						activeSession := telemetryRegistry.GetActiveSession()
						if v, ok := turnTimings.Load(activeSession); ok {
							if timing, ok := v.(*turnTiming); ok && timing.firstAudioAt.IsZero() {
								timing.firstAudioAt = time.Now()
								total := timing.firstAudioAt.Sub(timing.dispatchedAt).Milliseconds()
								firstToken := int64(-1)
								if !timing.firstTokenAt.IsZero() {
									firstToken = timing.firstTokenAt.Sub(timing.dispatchedAt).Milliseconds()
								}
								log.Printf("[Latency] turn_start->first_audio %dms (first_token %dms, synthesis %dms) session %s",
									total, firstToken, total-firstToken, activeSession)
							}
						}
					}
					sm.RecordSpokeNow()

					// Î¼-law: 1 byte per sample at 8000 Hz.
					durationMs := float64(len(frame)) / 8000.0 * 1000.0
					duration := time.Duration(durationMs) * time.Millisecond

					if err := outboundTrack.WriteSample(pionmedia.Sample{
						Data:     frame,
						Duration: duration,
					}, nil); err != nil {
						log.Printf("Error writing audio sample to outbound track: %v", err)
					}

					activeTelemetry := telemetryRegistry.GetActiveTelemetry()
					if activeTelemetry != nil {
						activeTelemetry.RecordOutboundPush()
					}

					now := time.Now()
					if nextFrameTime.IsZero() || now.After(nextFrameTime.Add(duration)) {
						nextFrameTime = now.Add(duration)
					} else {
						nextFrameTime = nextFrameTime.Add(duration)
					}

					// High-precision hybrid spin-yield pacing:
					// 1. Coarse sleep for (remaining - 2ms) using a timer when remaining > 3ms to release CPU.
					// 2. Fine spin-yield with runtime.Gosched() for the final <=3ms to eliminate OS scheduler jitter (<2ms).
					for {
						remaining := time.Until(nextFrameTime)
						if remaining <= 0 {
							break
						}

						if remaining > 3*time.Millisecond {
							coarseTimer := time.NewTimer(remaining - 2*time.Millisecond)
							select {
							case <-ctx.Done():
								coarseTimer.Stop()
								return
							case <-interruptChan:
								coarseTimer.Stop()
								drainQueue()
								goto nextPacingCycle
							case <-coarseTimer.C:
							}
						} else {
							select {
							case <-ctx.Done():
								return
							case <-interruptChan:
								drainQueue()
								goto nextPacingCycle
							default:
								runtime.Gosched()
							}
						}
					}
				}

				// If all frames of this chunk were pushed and no more audio is buffered,
				// check if turn audio has completed/flushed and revert cleanly to Listening.
				if ttsEngine.QueueLen() == 0 && ttsEngine.IsFlushed() && sm.Is(StateSpeaking) {
					transitionToListening(sm, telemetryRegistry)
					nextFrameTime = time.Time{}
				}
			nextPacingCycle:
			}
		}
	}()

	return room, nil
}

func transitionToListening(sm *AgentStateMachine, registry *TelemetryRegistry) {
	if sm.Is(StateSpeaking) {
		sm.Set(StateListening)
		activeSession := registry.GetActiveSession()
		if activeSession != "" {
			go registry.Get(activeSession).CompileAndReport()
		}
	} else {
		sm.Set(StateListening)
	}
}

// splitRecentSpeech turns the TTS engine's recent text buffer into individual
// lines, newest first, for the echo fingerprint.
func splitRecentSpeech(recent string) []string {
	if strings.TrimSpace(recent) == "" {
		return nil
	}
	parts := strings.FieldsFunc(recent, func(r rune) bool {
		return r == '\n' || r == '.' || r == '!' || r == '?'
	})
	out := make([]string, 0, len(parts))
	for i := len(parts) - 1; i >= 0; i-- {
		if p := strings.TrimSpace(parts[i]); p != "" {
			out = append(out, p)
		}
	}
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}
