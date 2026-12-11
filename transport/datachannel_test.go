package transport

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

type seqPayload struct {
	Event string `json:"event"`
	Seq   int    `json:"seq"`
}

func TestDataChannelBoundedQueueDropsOldest(t *testing.T) {
	reg := NewTelemetryRegistry()

	firstStarted := make(chan struct{})
	releaseConsumer := make(chan struct{})
	allDone := make(chan struct{})

	var mu sync.Mutex
	var received []int

	dispatcher := NewDataChannelDispatcher(
		nil,
		WithTelemetryRegistry(reg),
		WithEventHandler(func(senderID string, data []byte) {
			var p seqPayload
			if err := json.Unmarshal(data, &p); err != nil {
				t.Errorf("unmarshal failed: %v", err)
				return
			}
			if p.Seq == 0 {
				close(firstStarted)
				<-releaseConsumer
			}
			mu.Lock()
			received = append(received, p.Seq)
			total := len(received)
			mu.Unlock()
			if total == 33 { // event 0 + newest 32 (69..100)
				close(allDone)
			}
		}),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dispatcher.Start(ctx)

	// Push event 0 and wait until the consumer is blocked inside handler
	raw0, _ := json.Marshal(seqPayload{Event: "chord_detected", Seq: 0})
	dispatcher.Enqueue("student-1", raw0)
	select {
	case <-firstStarted:
	case <-time.After(1 * time.Second):
		t.Fatalf("consumer did not pick up initial event")
	}

	// Push 100 events (1..100) while consumer is blocked
	for i := 1; i <= 100; i++ {
		raw, _ := json.Marshal(seqPayload{Event: "chord_detected", Seq: i})
		dispatcher.Enqueue("student-1", raw)
	}

	if depth := dispatcher.QueueDepth(); depth != 32 {
		t.Fatalf("expected queue depth 32, got %d", depth)
	}
	if dropped := dispatcher.DroppedCount(); dropped != 68 {
		t.Fatalf("expected 68 dropped events, got %d", dropped)
	}

	telDepth, telDropped := reg.DataChannelQueueStats()
	if telDepth != 32 || telDropped != 68 {
		t.Fatalf("telemetry mismatch: depth=%d dropped=%d", telDepth, telDropped)
	}

	// Unblock consumer and verify the newest 32 (69..100) survive in order
	close(releaseConsumer)
	select {
	case <-allDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for surviving events to drain")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 33 {
		t.Fatalf("expected 33 total delivered events (0 + 69..100), got %d", len(received))
	}
	for idx := 1; idx < len(received); idx++ {
		want := 68 + idx // 69..100
		if received[idx] != want {
			t.Fatalf("at index %d: expected seq %d, got %d", idx, want, received[idx])
		}
	}
}
