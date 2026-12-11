package config

import (
	"os"
	"testing"
)

func TestConfigMissingKeysDegradesGracefully(t *testing.T) {
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	for _, k := range []string{
		"LIVEKIT_URL", "LIVEKIT_API_KEY", "LIVEKIT_API_SECRET",
		"TTS_API_KEY", "DEEPGRAM_API_KEY", "GROQ_API_KEY",
	} {
		t.Setenv(k, "")
	}

	cfg := Load()
	if len(cfg.MissingKeys) != 6 {
		t.Fatalf("expected 6 missing keys, got %d: %v", len(cfg.MissingKeys), cfg.MissingKeys)
	}
	if cfg.Features.LiveKit || cfg.Features.STT || cfg.Features.TTS || cfg.Features.LLM {
		t.Fatalf("expected all external features disabled when keys missing, got %+v", cfg.Features)
	}
}
