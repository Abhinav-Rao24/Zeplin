package main

import (
	"context"
	"embed"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/Abhinav-Rao24/Zeplin/brain"
	"github.com/Abhinav-Rao24/Zeplin/config"
	"github.com/Abhinav-Rao24/Zeplin/lessons"
	"github.com/Abhinav-Rao24/Zeplin/memory"
	"github.com/Abhinav-Rao24/Zeplin/transport"
	"github.com/Abhinav-Rao24/Zeplin/tts"
)

//go:embed all:client
var clientFS embed.FS

//go:embed client/worklet/guitar-dsp-processor.js
var workletScript []byte

func main() {
	log.Println("Starting Zeplin Guitar Co-Pilot...")
	if len(workletScript) == 0 {
		log.Fatal("Embedded AudioWorklet client/worklet/guitar-dsp-processor.js is empty")
	}
	log.Printf("Embedded AudioWorklet verified (%d bytes)", len(workletScript))

	// ── Configuration ─────────────────────────────────────────────────────
	cfg := config.Load()
	log.Println("Configuration loaded.")

	// ── SQLite Persistent Session Store (pure Go, zero CGO) ───────────────
	dbPath := "zeplin_guitar.db"
	sqlStore, err := memory.NewSQLiteStore(dbPath)
	if err != nil {
		log.Fatalf("Failed to initialize SQLite store: %v", err)
	}
	defer sqlStore.Close()
	log.Printf("SQLite session store initialized at %s", dbPath)

	// ── Groq Brain (guitar coach persona) ─────────────────────────────────
	ctx := context.Background()
	var brainEngine *brain.Brain
	if cfg.Features.LLM {
		var bErr error
		brainEngine, bErr = brain.NewBrain(ctx, cfg.GroqAPIKey, sqlStore)
		if bErr != nil {
			log.Printf("[Startup] WARNING: Failed to initialize Groq brain (%v); LLM features disabled", bErr)
			cfg.Features.LLM = false
		} else {
			log.Println("Guitar coach brain (Groq/Llama) initialized.")
		}
	} else {
		log.Println("[Startup] GROQ_API_KEY missing — LLM features disabled.")
	}

	// ── Deepgram TTS Streaming Engine ─────────────────────────────────────
	var ttsEngine *tts.DeepgramStreamTTS
	if cfg.Features.TTS {
		var tErr error
		ttsEngine, tErr = tts.NewDeepgramStreamTTS(cfg.DeepgramAPIKey)
		if tErr != nil {
			log.Printf("[Startup] WARNING: Failed to initialize Deepgram TTS (%v); falling back to UI-only coaching", tErr)
			cfg.Features.TTS = false
		} else {
			defer ttsEngine.Close()
			log.Println("Deepgram TTS engine initialized.")
		}
	} else {
		log.Println("[Startup] TTS_API_KEY / DEEPGRAM_API_KEY missing — TTS disabled, using UI-only coaching.")
	}

	// ── Lesson Orchestrator ────────────────────────────────────────────────
	orchestrator := lessons.NewOrchestrator(brainEngine, ttsEngine, nil)
	orchestrator.SetStore(sqlStore)
	orchestrator.SetLLMTimeout(cfg.LLMTimeout)
	orchestrator.SetTTSQueueCap(cfg.TTSQueueCap)
	orchestrator.SetPerStringDiagnostics(cfg.PerStringDiagnostics)
	defer orchestrator.Close()
	log.Println("Lesson orchestrator initialized with SQLite persistence.")

	// ── HTTP Client Server (embed.FS + /api/token → localhost:8080) ────────
	subFS, err := fs.Sub(clientFS, "client")
	if err != nil {
		log.Fatalf("Failed to sub into client FS: %v", err)
	}
	transport.ServeClient(transport.HTTPServerConfig{
		Port:             cfg.HTTPPort,
		LivekitURL:       cfg.LivekitURL,
		LivekitAPIKey:    cfg.LivekitAPIKey,
		LivekitAPISecret: cfg.LivekitAPISecret,
		DefaultRoom:      "voice-agent-room",
		Store:            sqlStore,
		Features:         cfg.Features,
		MissingKeys:      cfg.MissingKeys,
	}, subFS)
	log.Printf("Client available at http://localhost:%s", cfg.HTTPPort)

	// ── LiveKit Room Connection ────────────────────────────────────────────
	if cfg.Features.LiveKit {
		room, lkErr := transport.ConnectLiveKit(
			cfg.LivekitURL,
			cfg.LivekitAPIKey,
			cfg.LivekitAPISecret,
			cfg.DeepgramAPIKey,
			brainEngine,
			ttsEngine,
			orchestrator,
		)
		if lkErr != nil {
			log.Printf("[Startup] WARNING: Failed to connect to LiveKit (%v); running in degraded HTTP-only mode", lkErr)
			cfg.Features.LiveKit = false
		} else {
			defer room.Disconnect()
		}
	} else {
		log.Println("[Startup] LiveKit credentials missing — running in degraded local mode.")
	}

	// ── Signal Handling ────────────────────────────────────────────────────
	log.Println("Zeplin Guitar Co-Pilot is active. Open http://localhost:" + cfg.HTTPPort + " in your browser.")
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan

	log.Println("Shutting down Zeplin Guitar Co-Pilot...")
}
