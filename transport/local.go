package transport

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Abhinav-Rao24/Zeplin/coach"
	"github.com/Abhinav-Rao24/Zeplin/config"
	"github.com/Abhinav-Rao24/Zeplin/dsp"
	"github.com/Abhinav-Rao24/Zeplin/lessons"
	"github.com/Abhinav-Rao24/Zeplin/memory"
)

// The local practice API is Zeplin's zero-key path. It gives the browser a
// complete practice loop (start, strum, coach, advance, summarise) over plain
// HTTP, so the app is fully playable without LiveKit, Deepgram or an LLM key.
// When those keys exist the LiveKit path runs instead and this API stays
// available for the same screens, the dev audio-file mode and tests.

const defaultLocalStudent = "student-1"

// sseClient is one connected event stream.
type sseClient struct {
	ch     chan []byte
	closed atomic.Bool
}

// eventHub fans orchestrator output out to SSE subscribers. Slow clients are
// dropped rather than allowed to block the audio fast path.
type eventHub struct {
	mu      sync.Mutex
	clients map[*sseClient]struct{}
	dropped atomic.Int64
	sent    atomic.Int64
}

func newEventHub() *eventHub {
	return &eventHub{clients: make(map[*sseClient]struct{})}
}

func (h *eventHub) subscribe() *sseClient {
	c := &sseClient{ch: make(chan []byte, 64)}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	return c
}

func (h *eventHub) unsubscribe(c *sseClient) {
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.ch)
	}
	h.mu.Unlock()
}

// broadcast sends one SSE frame to every subscriber.
func (h *eventHub) broadcast(payload []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c.ch <- payload:
			h.sent.Add(1)
		default:
			h.dropped.Add(1)
		}
	}
}

func (h *eventHub) broadcastJSON(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Printf("[LocalAPI] marshal failed: %v", err)
		return
	}
	h.broadcast(data)
}

// lineSink is the TTS runner used in local mode: instead of synthesising
// speech it pushes the coaching line to the browser, which speaks it with the
// platform voice. Same orchestrator path, no key required.
type lineSink struct {
	hub *eventHub
}

func (s *lineSink) Speak(text string) error {
	return s.SpeakFor("", text)
}

func (s *lineSink) SpeakFor(sessionID, text string) error {
	s.hub.broadcastJSON(map[string]any{
		"event":      "coach_line",
		"session_id": sessionID,
		"text":       text,
		"at":         time.Now().UnixMilli(),
	})
	return nil
}

// LocalAPI serves the practice endpoints.
type LocalAPI struct {
	orch     *lessons.Orchestrator
	hub      *eventHub
	store    *memory.SQLiteStore
	features config.FeatureAvailability
}

// NewLocalAPI wires the orchestrator's publisher and speech sink to an SSE hub.
func NewLocalAPI(orch *lessons.Orchestrator, store *memory.SQLiteStore, features config.FeatureAvailability) *LocalAPI {
	hub := newEventHub()
	api := &LocalAPI{orch: orch, hub: hub, store: store, features: features}
	if orch != nil {
		orch.SetPublisher(func(update dsp.UIStateUpdate) {
			hub.broadcastJSON(map[string]any{"event": "state", "state": update})
		})
		// Local mode has no server VAD, so this fires only when a speech window
		// is opened or closed by the same orchestrator path the voice transport
		// uses. The browser forwards it to the worklet unchanged.
		orch.SetSpeechPublisher(func(sessionID string, active bool) {
			hub.broadcastJSON(map[string]any{
				"event":         "speech_window",
				"session_id":    sessionID,
				"speech_active": active,
			})
		})
		orch.SetTTSRunnerIfUnset(&lineSink{hub: hub})
		orch.SetMode("local")
		// Local mode has no server-side audio to cut, but it does own the queue
		// of lines waiting to be spoken. On barge-in, drop them and tell the
		// browser to stop whatever it is saying right now.
		orch.SetInterruptHandler(func(sessionID string) {
			dropped := orch.ClearPendingSpeech()
			hub.broadcastJSON(map[string]any{
				"event":         "barge_in",
				"session_id":    sessionID,
				"dropped_lines": dropped,
				"at":            time.Now().UnixMilli(),
			})
		})
	}
	return api
}

// Register installs the practice routes on mux.
func (a *LocalAPI) Register(mux *http.ServeMux) {
	mux.HandleFunc("/api/chords", a.handleChords)
	mux.HandleFunc("/api/curriculum", a.handleCurriculum)
	mux.HandleFunc("/api/coach/cues", a.handleCues)
	mux.HandleFunc("/api/metrics", a.handleMetrics)
	mux.HandleFunc("/api/session", a.handleSessionStart)
	mux.HandleFunc("/api/session/", a.handleSessionSubroutes)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("[LocalAPI] encode failed: %v", err)
	}
}

func methodNotAllowed(w http.ResponseWriter, allowed ...string) {
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
}

type chordView struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	DisplayName  string   `json:"display_name"`
	Root         int      `json:"root"`
	PitchClasses []int    `json:"pitch_classes"`
	Frets        []int    `json:"frets"`
	Fingers      []int    `json:"fingers"`
	MutedStrings []int    `json:"muted_strings"`
	Notes        []string `json:"notes"`
}

func (a *LocalAPI) handleChords(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	chords := make([]chordView, 0, len(lessons.V1ChordLibrary))
	for _, def := range lessons.V1ChordLibrary {
		chords = append(chords, chordView{
			ID:           def.Name,
			Name:         def.Name,
			DisplayName:  def.DisplayName,
			Root:         def.Root,
			PitchClasses: def.PitchClasses,
			Frets:        def.OpenStringFingering,
			Fingers:      lessons.FingersOf(def.Name),
			MutedStrings: def.MutedStrings,
			Notes:        lessons.NotesOf(def.Name),
		})
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{"chords": chords, "count": len(chords)})
}

func (a *LocalAPI) handleCurriculum(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	steps := make([]map[string]any, 0, len(lessons.V1Curriculum))
	for i, st := range lessons.V1Curriculum {
		steps = append(steps, map[string]any{
			"id":              st.ID,
			"index":           i,
			"name":            st.Name,
			"exercise":        string(st.Exercise),
			"target_chord":    st.TargetChord,
			"second_chord":    st.SecondChord,
			"reps_to_advance": st.RepsToAdvance,
		})
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{"steps": steps, "count": len(steps)})
}

func (a *LocalAPI) handleCues(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{
		"cues": coach.CueCatalog(lessons.AllShapes()),
		"policy": map[string]any{
			"bandwidth_confidence":    coach.BandwidthConfidence,
			"ambiguity_margin":        coach.AmbiguityMargin,
			"min_strums_between_cues": coach.MinStrumsBetweenCues,
			"quiet_after_clean":       coach.QuietAfterClean,
		},
	})
}

func (a *LocalAPI) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"latency": a.orch.Latency(),
		"events": map[string]any{
			"sse_clients": a.hub.clientCount(),
			"sse_sent":    a.hub.sent.Load(),
			"sse_dropped": a.hub.dropped.Load(),
		},
		"tts": map[string]any{
			"queue_depth": a.orch.TTSQueueDepth(),
			"dropped":     a.orch.TTSDropped(),
		},
		"llm_dropped_late": a.orch.DroppedLateReplies(),
	})
}

func (h *eventHub) clientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (a *LocalAPI) handleSessionStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	var body struct {
		Student string `json:"student"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	id := strings.TrimSpace(body.Student)
	if id == "" {
		id = defaultLocalStudent
	}
	a.orch.StartSession(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"session_id": id,
		"mode":       "local",
		"features":   a.features,
		"state":      a.orch.Snapshot(id),
	})
}

// handleSessionSubroutes parses /api/session/{id}/{action}.
func (a *LocalAPI) handleSessionSubroutes(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/session/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "missing session id"})
		return
	}
	id := parts[0]
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	switch action {
	case "state":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		writeJSON(w, http.StatusOK, a.orch.Snapshot(id))

	case "strum":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		var evt dsp.ChordEvent
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		if err := dec.Decode(&evt); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid chord event: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, a.orch.HandleChordEventSync(id, evt))

	case "target":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		var body struct {
			Chord string `json:"chord"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil || body.Chord == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected {\"chord\":\"<id>\"}"})
			return
		}
		if lessons.ChordByName(body.Chord) == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown chord: " + body.Chord})
			return
		}
		a.orch.SetTargetChord(id, body.Chord)
		writeJSON(w, http.StatusOK, a.orch.Snapshot(id))

	case "next":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		a.orch.AdvanceChord(id)
		writeJSON(w, http.StatusOK, a.orch.Snapshot(id))

	case "end":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		state := a.orch.Snapshot(id)
		a.orch.CloseSession(id)
		writeJSON(w, http.StatusOK, map[string]any{"summary": state.Stats, "state": state})

	case "events":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		a.streamEvents(w, r, id)

	case "talk":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		var body struct {
			Active bool `json:"active"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected {\"active\":true|false}"})
			return
		}
		a.orch.SetTalkActive(id, body.Active)
		writeJSON(w, http.StatusOK, map[string]any{"talk_active": body.Active})

	case "speech":
		// Speech input needs a recogniser; without Deepgram or a browser STT
		// bridge this endpoint reports the gap instead of pretending to listen.
		writeJSON(w, http.StatusNotImplemented, map[string]string{
			"error": "voice input requires a speech-to-text provider; use the on-screen controls in local mode",
		})

	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown action: " + action})
	}
}

func (a *LocalAPI) streamEvents(w http.ResponseWriter, r *http.Request, id string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	client := a.hub.subscribe()
	defer a.hub.unsubscribe(client)

	// Prime the client with the current state so a late subscriber is not blank.
	if data, err := json.Marshal(map[string]any{"event": "state", "state": a.orch.Snapshot(id)}); err == nil {
		fmt.Fprintf(w, "data: %s\n\n", data)
		flusher.Flush()
	}

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case payload, open := <-client.ch:
			if !open {
				return
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
