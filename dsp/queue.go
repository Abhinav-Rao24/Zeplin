package dsp

import (
	"context"
	"sync"
	"sync/atomic"
)

// DropOldestQueue is a thread-safe, bounded FIFO queue that never blocks on Push.
// When full, Push drops the oldest element, increments the drop counter, and enqueues the newest.
type DropOldestQueue[T any] struct {
	mu      sync.Mutex
	cap     int
	buf     []T
	dropped atomic.Int64
	notify  chan struct{}
	closed  bool
}

// NewDropOldestQueue creates a DropOldestQueue with the given capacity (defaults to 32 if <= 0).
func NewDropOldestQueue[T any](capacity int) *DropOldestQueue[T] {
	if capacity <= 0 {
		capacity = 32
	}
	return &DropOldestQueue[T]{
		cap:    capacity,
		buf:    make([]T, 0, capacity),
		notify: make(chan struct{}, 1),
	}
}

// Push enqueues item without blocking. If the queue is at capacity, the oldest
// item is dropped and the drop counter is incremented.
func (q *DropOldestQueue[T]) Push(item T) (droppedOldest bool) {
	_, droppedOldest = q.PushReturningDropped(item)
	return droppedOldest
}

// PushReturningDropped enqueues item without blocking, returning any dropped
// oldest item when the queue was at capacity.
func (q *DropOldestQueue[T]) PushReturningDropped(item T) (dropped T, wasDropped bool) {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return dropped, false
	}
	if len(q.buf) >= q.cap {
		dropped = q.buf[0]
		q.buf = append(q.buf[:0], q.buf[1:]...)
		q.dropped.Add(1)
		wasDropped = true
	}
	q.buf = append(q.buf, item)
	q.mu.Unlock()

	select {
	case q.notify <- struct{}{}:
	default:
	}
	return dropped, wasDropped
}

// Pop blocks until an item is available, the queue is closed, or ctx is cancelled.
func (q *DropOldestQueue[T]) Pop(ctx context.Context) (T, bool) {
	for {
		q.mu.Lock()
		if len(q.buf) > 0 {
			item := q.buf[0]
			var zero T
			q.buf[0] = zero
			q.buf = q.buf[1:]
			q.mu.Unlock()
			return item, true
		}
		if q.closed {
			q.mu.Unlock()
			var zero T
			return zero, false
		}
		q.mu.Unlock()

		select {
		case <-q.notify:
		case <-ctx.Done():
			var zero T
			return zero, false
		}
	}
}

// TryPop pops the oldest item if present without blocking.
func (q *DropOldestQueue[T]) TryPop() (T, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.buf) == 0 {
		var zero T
		return zero, false
	}
	item := q.buf[0]
	var zero T
	q.buf[0] = zero
	q.buf = q.buf[1:]
	return item, true
}

// Len returns the current number of queued items.
func (q *DropOldestQueue[T]) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.buf)
}

// Cap returns the configured capacity.
func (q *DropOldestQueue[T]) Cap() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cap
}

// SetCapacity updates the queue capacity, dropping oldest items if shrinking below current depth.
func (q *DropOldestQueue[T]) SetCapacity(capacity int) {
	if capacity <= 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cap = capacity
	if len(q.buf) > q.cap {
		excess := len(q.buf) - q.cap
		q.dropped.Add(int64(excess))
		q.buf = append(q.buf[:0], q.buf[excess:]...)
	}
}

// Dropped returns the total number of dropped items.
func (q *DropOldestQueue[T]) Dropped() int64 {
	return q.dropped.Load()
}

// Close marks the queue closed and wakes any waiting Pop calls.
func (q *DropOldestQueue[T]) Close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	select {
	case q.notify <- struct{}{}:
	default:
	}
}
