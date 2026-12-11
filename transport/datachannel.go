package transport

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"strconv"
	"strings"

	lksdk "github.com/livekit/server-sdk-go/v2"

	"github.com/Abhinav-Rao24/Zeplin/dsp"
	"github.com/Abhinav-Rao24/Zeplin/lessons"
)

const DefaultDataChannelQueueCap = 32

// DataChannelEvent is a raw payload received from a LiveKit DataChannel participant.
type DataChannelEvent struct {
	SenderID string
	Data     []byte
}

// DataChannelOption configures AttachDataChannelHandler.
type DataChannelOption func(*DataChannelDispatcher)

// WithQueueCapacity sets the bounded DataChannel event queue capacity.
func WithQueueCapacity(capacity int) DataChannelOption {
	return func(d *DataChannelDispatcher) {
		if capacity > 0 {
			d.queue.SetCapacity(capacity)
		}
	}
}

// WithTelemetryRegistry attaches a TelemetryRegistry for reporting queue depth and drops.
func WithTelemetryRegistry(reg *TelemetryRegistry) DataChannelOption {
	return func(d *DataChannelDispatcher) {
		d.registry = reg
	}
}

// WithEventHandler overrides the default orchestrator event handler (useful for tests).
func WithEventHandler(fn func(senderID string, data []byte)) DataChannelOption {
	return func(d *DataChannelDispatcher) {
		d.handler = fn
	}
}

// DataChannelDispatcher decouples the LiveKit DataChannel callback from the
// orchestrator via a bounded drop-oldest queue.
type DataChannelDispatcher struct {
	orch     *lessons.Orchestrator
	queue    *dsp.DropOldestQueue[DataChannelEvent]
	registry *TelemetryRegistry
	handler  func(senderID string, data []byte)
}

// NewDataChannelDispatcher creates a bounded DataChannelDispatcher.
func NewDataChannelDispatcher(orch *lessons.Orchestrator, opts ...DataChannelOption) *DataChannelDispatcher {
	cap := DefaultDataChannelQueueCap
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("DATACHANNEL_QUEUE_CAP"))); err == nil && v > 0 {
		cap = v
	}
	d := &DataChannelDispatcher{
		orch:  orch,
		queue: dsp.NewDropOldestQueue[DataChannelEvent](cap),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(d)
		}
	}
	return d
}

// Enqueue pushes a DataChannel payload onto the bounded queue without blocking.
// If full, the oldest queued event is dropped and the drop counter is incremented.
func (d *DataChannelDispatcher) Enqueue(senderID string, data []byte) {
	if senderID == "" {
		senderID = "unknown"
	}
	cp := append([]byte(nil), data...)
	d.queue.Push(DataChannelEvent{
		SenderID: senderID,
		Data:     cp,
	})
	if d.registry != nil {
		d.registry.RecordDataChannelQueue(d.queue.Len(), d.queue.Dropped())
	}
}

// QueueDepth returns the current number of buffered events.
func (d *DataChannelDispatcher) QueueDepth() int {
	return d.queue.Len()
}

// DroppedCount returns the total number of dropped events.
func (d *DataChannelDispatcher) DroppedCount() int64 {
	return d.queue.Dropped()
}

// Start launches the consumer goroutine until ctx is cancelled.
func (d *DataChannelDispatcher) Start(ctx context.Context) {
	go func() {
		for {
			evt, ok := d.queue.Pop(ctx)
			if !ok {
				return
			}
			if d.registry != nil {
				d.registry.RecordDataChannelQueue(d.queue.Len(), d.queue.Dropped())
			}
			if d.handler != nil {
				d.handler(evt.SenderID, evt.Data)
			} else {
				d.dispatchToOrchestrator(evt.SenderID, evt.Data)
			}
		}
	}()
}

func (d *DataChannelDispatcher) dispatchToOrchestrator(senderID string, data []byte) {
	orch := d.orch
	if orch == nil {
		return
	}

	// Peek at the "event" discriminator field before full decode.
	var envelope struct {
		Event string `json:"event"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		log.Printf("[DataChannel] Malformed JSON from %s: %v", senderID, err)
		return
	}

	switch envelope.Event {
	case "student_connected", "start_session":
		var payload struct {
			Chord string `json:"chord"`
		}
		if err := json.Unmarshal(data, &payload); err == nil && payload.Chord != "" {
			orch.SetTargetChordQuiet(senderID, payload.Chord)
		}
		log.Printf("[DataChannel] Student connected handshake from %s — triggering verbal greeting", senderID)
		orch.StartSession(senderID)

	case "set_target_chord":
		var payload struct {
			Chord string `json:"chord"`
		}
		if err := json.Unmarshal(data, &payload); err == nil && payload.Chord != "" {
			log.Printf("[DataChannel] Setting target chord to %s for %s", payload.Chord, senderID)
			orch.SetTargetChord(senderID, payload.Chord)
		}

	case "student_speech", "speech_transcript":
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(data, &payload); err == nil && payload.Text != "" {
			log.Printf("[DataChannel] Student speech from %s: %q", senderID, payload.Text)
			orch.HandleSpeech(context.Background(), senderID, payload.Text)
		}

	case "chord_detected":
		var evt dsp.ChordEvent
		if err := json.Unmarshal(data, &evt); err != nil {
			log.Printf("[DataChannel] Failed to decode ChordEvent from %s: %v", senderID, err)
			return
		}
		log.Printf("[DataChannel] ChordEvent from %s: %s (conf=%.2f)", senderID, evt.DetectedChord, evt.Confidence)
		orch.HandleChordEvent(senderID, evt)

	case "calibration_f0":
		var evt dsp.TuningCalibrationEvent
		if err := json.Unmarshal(data, &evt); err != nil {
			log.Printf("[DataChannel] Failed to decode TuningCalibrationEvent from %s: %v", senderID, err)
			return
		}
		log.Printf("[DataChannel] Tuning calibration from %s: %s @ %.1f Hz", senderID, evt.Note, evt.Hz)
		orch.HandleTuningCalibration(senderID, evt)

	default:
		log.Printf("[DataChannel] Unknown event type %q from %s — ignoring", envelope.Event, senderID)
	}
}

// AttachDataChannelHandler wires the LiveKit room's OnDataReceived callback to a
// bounded drop-oldest queue consumed by the lesson orchestrator.
func AttachDataChannelHandler(roomCB *lksdk.RoomCallback, orch *lessons.Orchestrator, opts ...DataChannelOption) *DataChannelDispatcher {
	dispatcher := NewDataChannelDispatcher(orch, opts...)
	dispatcher.Start(context.Background())

	roomCB.OnDataReceived = func(data []byte, params lksdk.DataReceiveParams) {
		dispatcher.Enqueue(params.SenderIdentity, data)
	}
	return dispatcher
}

// PublishDataChannelUpdate sends a UIStateUpdate to all participants in the
// room as a reliable DataChannel message (JSON encoded).
func PublishDataChannelUpdate(room *lksdk.Room, update dsp.UIStateUpdate) {
	data, err := json.Marshal(update)
	if err != nil {
		log.Printf("[DataChannel] Failed to marshal UIStateUpdate: %v", err)
		return
	}
	if err := room.LocalParticipant.PublishData(data, lksdk.WithDataPublishReliable(true)); err != nil {
		log.Printf("[DataChannel] Failed to publish UIStateUpdate: %v", err)
	}
}

// SpeechActiveNotifier returns a function that the VAD/STT layer can call
// to set the speech-active gate on the orchestrator, suppressing chord
// analysis during vocal activity.
func SpeechActiveNotifier(orch *lessons.Orchestrator, sessionID string) func(active bool) {
	return func(active bool) {
		orch.SetSpeechActive(sessionID, active)
	}
}

// SpeechTurnHandler returns a function to be called by the STT layer on a
// finalized transcript. It routes the speech to the orchestrator's brain path.
func SpeechTurnHandler(orch *lessons.Orchestrator, ctx context.Context) func(sessionID, transcript string) {
	return func(sessionID, transcript string) {
		go orch.HandleSpeech(ctx, sessionID, transcript)
	}
}
