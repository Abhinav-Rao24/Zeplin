package stt

import (
	"context"
	"fmt"
	"log"
	"math/rand"
	"os"
	"time"

	msginterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/api/listen/v1/websocket/interfaces"
	"github.com/deepgram/deepgram-go-sdk/v3/pkg/client/interfaces"
	"github.com/deepgram/deepgram-go-sdk/v3/pkg/client/listen"
)

const sttConnectTimeout = 3 * time.Second

// deepgramCallback implements msginterfaces.LiveMessageCallback
type deepgramCallback struct {
	onTranscript func(transcript string, isFinal bool, confidence float64)
}

func (c *deepgramCallback) Open(or *msginterfaces.OpenResponse) error { return nil }

func (c *deepgramCallback) Message(mr *msginterfaces.MessageResponse) error {
	if len(mr.Channel.Alternatives) > 0 {
		transcript := mr.Channel.Alternatives[0].Transcript
		if transcript != "" {
			log.Printf("[Deepgram STT] (isFinal: %t): %q", mr.IsFinal, transcript)
			if c.onTranscript != nil {
				conf := 0.0
				if mr.Channel.Alternatives[0].Confidence > 0 {
					conf = mr.Channel.Alternatives[0].Confidence
				}
				c.onTranscript(transcript, mr.IsFinal, conf)
			} else {
				fmt.Printf("[Live Transcript] (final: %t) %s\n", mr.IsFinal, transcript)
			}
		}
	}
	return nil
}
func (c *deepgramCallback) Metadata(md *msginterfaces.MetadataResponse) error            { return nil }
func (c *deepgramCallback) SpeechStarted(ssr *msginterfaces.SpeechStartedResponse) error { return nil }
func (c *deepgramCallback) UtteranceEnd(ur *msginterfaces.UtteranceEndResponse) error    { return nil }
func (c *deepgramCallback) Close(cr *msginterfaces.CloseResponse) error                  { return nil }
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

// NewDeepgramStreamSTT creates and starts a new Deepgram live transcription session
// with a 3s connection timeout and one jittered retry.
func NewDeepgramStreamSTT(apiKey string, onTranscript func(transcript string, isFinal bool, confidence float64)) (*DeepgramStreamSTT, error) {
	if apiKey == "" {
		return nil, fmt.Errorf("deepgram STT API key is missing")
	}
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
		// 150 ms, not 500. Endpointing is dead time on every turn: the reply cannot
		// start until Deepgram decides the utterance ended, and 500 ms of that was
		// most of the gap between his question and Zeplin answering. Short
		// endpointing fragments a sentence, which the interim path below covers by
		// starting the turn on a stable partial instead of waiting for the final.
		Endpointing: "150",
		VadEvents:   true,
		Keyterm: []string{
			"fretboard",
			"fret",
			"frets",
			"strum",
			"strumming",
			"chord",
			"chords",
			"inversion",
			"tuning",
			"capo",
			"guitar",
			"pick",
			"barre",
		},
	}

	cb := &deepgramCallback{
		onTranscript: onTranscript,
	}

	connectOnce := func() (*listen.WSCallback, error) {
		ws, err := listen.NewWebSocketUsingCallbackWithDefaults(ctx, tOptions, cb)
		if err != nil {
			return nil, fmt.Errorf("failed to create Deepgram WS: %v", err)
		}
		resCh := make(chan bool, 1)
		go func() {
			resCh <- ws.Connect()
		}()
		select {
		case ok := <-resCh:
			if !ok {
				ws.Finish()
				return nil, fmt.Errorf("failed to connect to Deepgram WS")
			}
			return ws, nil
		case <-time.After(sttConnectTimeout):
			ws.Finish()
			return nil, fmt.Errorf("deepgram STT connect timed out after %v", sttConnectTimeout)
		}
	}

	ws, err := connectOnce()
	if err != nil {
		jitter := time.Duration(150+rand.Intn(150)) * time.Millisecond
		log.Printf("[STT] Initial connect failed (%v); retrying once in %v...", err, jitter)
		time.Sleep(jitter)
		ws, err = connectOnce()
		if err != nil {
			cancel()
			return nil, err
		}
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
	if d == nil || d.ws == nil {
		return 0, fmt.Errorf("deepgram stt stream unavailable")
	}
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
