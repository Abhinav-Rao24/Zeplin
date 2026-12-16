package config

import (
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// FeatureAvailability tracks which external integrations have credentials configured.
type FeatureAvailability struct {
	LiveKit              bool `json:"livekit"`
	STT                  bool `json:"stt"`
	TTS                  bool `json:"tts"`
	LLM                  bool `json:"llm"`
	PerStringDiagnostics bool `json:"per_string_diagnostics"`
}

// Config holds the environment variables and degraded-mode feature flags.
type Config struct {
	LivekitURL       string
	LivekitAPIKey    string
	LivekitAPISecret string
	TTSAPIKey        string
	DeepgramAPIKey   string
	GroqAPIKey       string

	MissingKeys []string
	Features    FeatureAvailability

	// Guitar co-pilot settings (all optional with sensible defaults)

	// HTTPPort is the port for the embedded client web server. Default: "8080".
	HTTPPort string
	// RMSGateDBFS is the minimum RMS level (in dBFS) for Gate 1 of chord
	// analysis. Signals below this are treated as dead strums. Default: "-40".
	RMSGateDBFS string
	// TuningToleranceCents is the maximum acceptable tuning offset in cents
	// before Zeplin warns the student to retune. Default: "20".
	TuningToleranceCents string
	// DataChannelQueueCap is the bounded capacity of the DataChannel event queue. Default: 32.
	DataChannelQueueCap int
	// TTSQueueCap is the bounded capacity of the TTS utterance queue. Default: 1.
	TTSQueueCap int
	// LLMTimeout is the per-turn timeout for slow-path LLM calls. Default: 5s.
	LLMTimeout time.Duration
	// PerStringDiagnostics enables experimental per-string muted/buzz detection. Default: false.
	PerStringDiagnostics bool
}

// Load verifies and loads required configuration variables from a .env file and environment
func Load() *Config {
	err := godotenv.Load()
	if err != nil {
		log.Printf("Warning: Could not load .env file from root directory: %v", err)
	}

	requiredKeys := []string{
		"LIVEKIT_URL",
		"LIVEKIT_API_KEY",
		"LIVEKIT_API_SECRET",
		"TTS_API_KEY",
		"DEEPGRAM_API_KEY",
		"GROQ_API_KEY",
	}

	var missingKeys []string

	for _, key := range requiredKeys {
		val := os.Getenv(key)
		if strings.TrimSpace(val) == "" {
			missingKeys = append(missingKeys, key)
			log.Printf("[Config] WARNING: Required key %s is missing — affected features will be marked off", key)
		}
	}

	httpPort := strings.TrimSpace(os.Getenv("HTTP_PORT"))
	if httpPort == "" {
		httpPort = "8080"
	}
	rmsGate := strings.TrimSpace(os.Getenv("RMS_GATE_DBFS"))
	if rmsGate == "" {
		rmsGate = "-40"
	}
	tuningTol := strings.TrimSpace(os.Getenv("TUNING_TOLERANCE_CENTS"))
	if tuningTol == "" {
		tuningTol = "20"
	}

	dcQueueCap := 32
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("DATACHANNEL_QUEUE_CAP"))); err == nil && v > 0 {
		dcQueueCap = v
	}
	ttsQueueCap := 1
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("TTS_QUEUE_CAP"))); err == nil && v > 0 {
		ttsQueueCap = v
	}
	llmTimeout := 8 * time.Second
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("LLM_TIMEOUT_MS"))); err == nil && v > 0 {
		llmTimeout = time.Duration(v) * time.Millisecond
	}
	perString := false
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("PER_STRING_DIAGNOSTICS"))); v == "true" || v == "1" {
		perString = true
	}

	lkURL := strings.TrimSpace(os.Getenv("LIVEKIT_URL"))
	lkKey := strings.TrimSpace(os.Getenv("LIVEKIT_API_KEY"))
	lkSecret := strings.TrimSpace(os.Getenv("LIVEKIT_API_SECRET"))
	ttsKey := strings.TrimSpace(os.Getenv("TTS_API_KEY"))
	dgKey := strings.TrimSpace(os.Getenv("DEEPGRAM_API_KEY"))
	// Any OpenAI-compatible endpoint can drive the coaching conversation:
	// Groq by default, or whatever LLM_BASE_URL points at. The key can come
	// from LLM_API_KEY so a non-Groq provider never has to masquerade as Groq.
	groqKey := strings.TrimSpace(os.Getenv("LLM_API_KEY"))
	if groqKey == "" {
		groqKey = strings.TrimSpace(os.Getenv("GROQ_API_KEY"))
	}

	features := FeatureAvailability{
		LiveKit:              lkURL != "" && lkKey != "" && lkSecret != "",
		STT:                  dgKey != "",
		TTS:                  ttsKey != "" && dgKey != "",
		LLM:                  groqKey != "",
		PerStringDiagnostics: perString,
	}

	return &Config{
		LivekitURL:           lkURL,
		LivekitAPIKey:        lkKey,
		LivekitAPISecret:     lkSecret,
		TTSAPIKey:            ttsKey,
		DeepgramAPIKey:       dgKey,
		GroqAPIKey:           groqKey,
		MissingKeys:          missingKeys,
		Features:             features,
		HTTPPort:             httpPort,
		RMSGateDBFS:          rmsGate,
		TuningToleranceCents: tuningTol,
		DataChannelQueueCap:  dcQueueCap,
		TTSQueueCap:          ttsQueueCap,
		LLMTimeout:           llmTimeout,
		PerStringDiagnostics: perString,
	}
}
