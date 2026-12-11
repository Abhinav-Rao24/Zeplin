package stt

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	msginterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/api/listen/v1/websocket/interfaces"
	"github.com/deepgram/deepgram-go-sdk/v3/pkg/client/interfaces"
	"github.com/deepgram/deepgram-go-sdk/v3/pkg/client/listen"
)

// deepgramCallback implements msginterfaces.LiveMessageCallback
type deepgramCallback struct {
	onTranscript    func(transcript string, isFinal bool)
}

func (c *deepgramCallback) Open(or *msginterfaces.OpenResponse) error { return nil }

func (c *deepgramCallback) Message(mr *msginterfaces.MessageResponse) error {
	if len(mr.Channel.Alternatives) > 0 {
		transcript := mr.Channel.Alternatives[0].Transcript
		if transcript != "" {
			log.Printf("[Deepgram STT] (isFinal: %t): %q", mr.IsFinal, transcript)
			if c.onTranscript != nil {
				c.onTranscript(transcript, mr.IsFinal)
			} else {
				fmt.Printf("[Live Transcript] (final: %t) %s\n", mr.IsFinal, transcript)
			}
		}
	}
	return nil
}
func (c *deepgramCallback) Metadata(md *msginterfaces.MetadataResponse) error { return nil }
func (c *deepgramCallback) SpeechStarted(ssr *msginterfaces.SpeechStartedResponse) error { return nil }
func (c *deepgramCallback) UtteranceEnd(ur *msginterfaces.UtteranceEndResponse) error { return nil }
func (c *deepgramCallback) Close(cr *msginterfaces.CloseResponse) error { return nil }
func (c *deepgramCallback) Error(er *msginterfaces.ErrorResponse) error {
	log.Printf("[Deepgram Error] %v", er.ErrMsg)
	return nil
}
func (c *deepgramCallback) UnhandledEvent(data []byte) error { return nil }

// DeepgramStreamSTT represents the STT client
type DeepgramStreamSTT struct {
	ws     *listen.WSCallback
	ctx    context.Context
	cancel context.CancelFunc
}

// NewDeepgramStreamSTT creates and starts a new Deepgram live transcription session.
func NewDeepgramStreamSTT(apiKey string, onTranscript func(transcript string, isFinal bool)) (*DeepgramStreamSTT, error) {
	os.Setenv("DEEPGRAM_API_KEY", apiKey)

	ctx, cancel := context.WithCancel(context.Background())

	tOptions := &interfaces.LiveTranscriptionOptions{
		Model:          "nova-3",
		Language:       "en-US",
		SmartFormat:    true,
		InterimResults: true,
		Encoding:       "linear16",
		SampleRate:     16000,
		Channels:       1,
		Endpointing:    "500",
		VadEvents:      true,
		Keywords: []string{
			"fretboard:3.0",
			"fret:2.5",
			"frets:2.5",
			"strum:2.0",
			"strumming:2.0",
			"chord:2.0",
			"chords:2.0",
			"inversion:2.0",
			"tuning:2.0",
			"capo:2.0",
			"guitar:2.0",
			"pick:2.0",
			"barre:2.0",
		},
	}

	cb := &deepgramCallback{
		onTranscript:    onTranscript,
	}

	// Initialize the websocket client
	ws, err := listen.NewWebSocketUsingCallbackWithDefaults(ctx, tOptions, cb)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to create Deepgram WS: %v", err)
	}

	// Connect
	bConnected := ws.Connect()
	if !bConnected {
		cancel()
		return nil, fmt.Errorf("failed to connect to Deepgram WS")
	}

	log.Println("Deepgram STT connection established.")

	stt := &DeepgramStreamSTT{
		ws:     ws,
		ctx:    ctx,
		cancel: cancel,
	}

	// Periodic KeepAlive to prevent Deepgram 1011 timeout during long student pauses / practice intervals
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := ws.KeepAlive(); err != nil {
					return
				}
			}
		}
	}()

	return stt, nil
}

// Write implements io.Writer so we can stream data (e.g. from OggWriter) directly to Deepgram
func (d *DeepgramStreamSTT) Write(p []byte) (n int, err error) {
	select {
	case <-d.ctx.Done():
		return 0, fmt.Errorf("deepgram stream context cancelled")
	default:
		_, err := d.ws.Write(p)
		if err != nil {
			log.Printf("Error sending audio to Deepgram: %v", err)
			return 0, err
		}
		return len(p), nil
	}
}

// Close closes the Deepgram connection
func (d *DeepgramStreamSTT) Close() error {
	d.cancel()
	d.ws.Stop()
	return nil
}
