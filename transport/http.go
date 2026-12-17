package transport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"time"

	"github.com/Abhinav-Rao24/Zeplin/config"
	"github.com/Abhinav-Rao24/Zeplin/lessons"
	"github.com/Abhinav-Rao24/Zeplin/memory"
	"github.com/Abhinav-Rao24/Zeplin/voicegate"
	"github.com/livekit/protocol/auth"
)

// HTTPServerConfig holds configuration for the client HTTP and token server.
type HTTPServerConfig struct {
	Port             string
	LivekitURL       string
	LivekitAPIKey    string
	LivekitAPISecret string
	DefaultRoom      string
	Store            *memory.SQLiteStore
	Features         config.FeatureAvailability
	MissingKeys      []string
	WorkletScript    []byte
	// Orchestrator enables the local practice API (/api/session/*). It is
	// optional: without it only the static client, token and summary routes run.
	Orchestrator *lessons.Orchestrator
}

// ServeClient starts the embedded HTTP server, serving static frontend assets
// and providing the /api/token and /api/summary endpoints.
//
// Access the client at http://localhost:<port>/
func ServeClient(cfg HTTPServerConfig, clientFS fs.FS) {
	mux := http.NewServeMux()

	// 0. Serve the AudioWorklet directly from embedded source memory.
	// The script is embedded, so an ETag over its bytes is stable for the life
	// of the binary: a browser that already has this build revalidates with a
	// 304 instead of downloading the processor again on every load, while a
	// rebuilt binary gets a new ETag and is picked up immediately.
	var workletETag string
	if len(cfg.WorkletScript) > 0 {
		sum := sha256.Sum256(cfg.WorkletScript)
		workletETag = `"` + hex.EncodeToString(sum[:8]) + `"`
	}
	mux.HandleFunc("/worklet/guitar-dsp-processor.js", func(w http.ResponseWriter, r *http.Request) {
		if len(cfg.WorkletScript) == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", workletETag)
		if match := r.Header.Get("If-None-Match"); match != "" && match == workletETag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write(cfg.WorkletScript)
	})

	// 1. Static client assets with explicit MIME headers for Windows compatibility
	if clientFS != nil {
		fileServer := http.FileServer(http.FS(clientFS))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path
			if len(path) >= 4 && path[len(path)-4:] == ".css" {
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
			} else if len(path) >= 3 && path[len(path)-3:] == ".js" {
				w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			} else if len(path) >= 4 && path[len(path)-4:] == ".mjs" {
				w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			} else if len(path) >= 5 && path[len(path)-5:] == ".wasm" {
				w.Header().Set("Content-Type", "application/wasm")
			} else if len(path) >= 4 && path[len(path)-4:] == ".svg" {
				w.Header().Set("Content-Type", "image/svg+xml")
			} else if len(path) >= 5 && path[len(path)-5:] == ".json" {
				w.Header().Set("Content-Type", "application/json")
			}
			fileServer.ServeHTTP(w, r)
		})
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("Frontend UI not built. Run `npm run build` in frontend/ to generate client/.\n"))
		})
	}

	// 2. Token minting endpoint (/api/token)
	mux.HandleFunc("/api/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		identity := r.URL.Query().Get("identity")
		if identity == "" {
			identity = "student-1"
		}
		room := r.URL.Query().Get("room")
		if room == "" {
			room = cfg.DefaultRoom
			if room == "" {
				room = "voice-agent-room"
			}
		}

		at := auth.NewAccessToken(cfg.LivekitAPIKey, cfg.LivekitAPISecret)
		grant := &auth.VideoGrant{
			RoomJoin: true,
			Room:     room,
		}
		at.AddGrant(grant).
			SetIdentity(identity).
			SetValidFor(24 * time.Hour)

		token, err := at.ToJWT()
		if err != nil {
			http.Error(w, fmt.Sprintf("Failed to generate token: %v", err), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token":        token,
			"url":          cfg.LivekitURL,
			"room":         room,
			"identity":     identity,
			"features":     cfg.Features,
			"missing_keys": cfg.MissingKeys,
		})
	})

	// 2b. Feature availability endpoint (/api/status)
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "application/json")
		mode := "livekit"
		if !cfg.Features.LiveKit {
			mode = "local"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"features":     cfg.Features,
			"missing_keys": cfg.MissingKeys,
			"mode":         mode,
			"api_version":  3,
			"barge_in": map[string]any{
				"rms_dbfs":   lessons.BargeInRmsDBFS,
				"confidence": lessons.BargeInMinConfidence,
			},
			// One plain line the UI shows once if the student tries to talk in a
			// build that cannot hear words. Served from lessons.Copy so the
			// wording lives in one place.
			"voice_note": lessons.Copy{VoiceInput: cfg.Features.STT}.GuitarOnlyNote(),
			// Voice gate thresholds, so they are visible instead of magic.
			"voice_gates": map[string]any{
				"vad_min_rms":             voicegate.Default().VADMinRMS,
				"speech_hold_ms":          voicegate.Default().SpeechHoldMs,
				"chord_onset_suppress_ms": voicegate.Default().ChordOnsetSuppressMs,
				"barge_in_min_confidence": voicegate.Default().BargeInMinConfidence,
				"min_utterance_ms":        voicegate.Default().MinUtteranceMs,
				"push_to_talk_default":    voicegate.Default().PushToTalkDefault,
			},
		})
	})

	// 3. Student practice summary & analytics endpoint (/api/summary)
	if cfg.Store != nil {
		mux.HandleFunc("/api/summary", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusOK)
				return
			}

			studentID := r.URL.Query().Get("student")
			if studentID == "" {
				studentID = "student-1"
			}
			summary, err := cfg.Store.GetStudentSummary(studentID)
			if err != nil {
				http.Error(w, fmt.Sprintf("Failed to get student summary: %v", err), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(summary)
		})
	}

	// 4. Local practice API — the zero-key path. Registered whenever an
	// orchestrator exists; it coexists with the LiveKit route above.
	if cfg.Orchestrator != nil {
		NewLocalAPI(cfg.Orchestrator, cfg.Store, cfg.Features).Register(mux)
	}

	addr := ":" + cfg.Port
	log.Printf("[HTTP] Guitar co-pilot client and API available at http://localhost%s", addr)

	go func() {
		if err := http.ListenAndServe(addr, mux); err != nil {
			log.Fatalf("[HTTP] Server error: %v", err)
		}
	}()
}
