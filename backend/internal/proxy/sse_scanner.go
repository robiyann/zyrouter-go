package proxy

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"sync/atomic"
	"time"
)

// PendingCompletionFlushTimeout bounds the wait for a deferred terminal event.
var PendingCompletionFlushTimeout = 3 * time.Second

// SSEEvent is one complete event from an event stream, with the labels the
// chunk-level API used to drop.
type SSEEvent struct {
	Event string // value of the `event:` field, empty when the stream omits it
	ID    string // value of the `id:` field, empty when absent
	Data  []byte // `data:` fields of the event, joined with \n
}

// ScanStream reads an SSE stream from r, accumulates complete events
// (per the SSE spec: fields separated by \n, an event ends at a blank
// line), joins all `data:` fields of each event into one payload, and
// invokes onChunk once per complete event.
func ScanStream(r io.Reader, onChunk func([]byte)) error {
	return ScanStreamEvents(r, func(ev SSEEvent) bool {
		if len(ev.Data) > 0 {
			onChunk(ev.Data)
		}
		return true
	})
}

// ScanStreamEvents is ScanStream with the event's own labels attached and with
// the option to stop reading early.
func ScanStreamEvents(r io.Reader, onEvent func(ev SSEEvent) bool) error {
	return scanEvents(r, nil, onEvent)
}

// ScanStreamWithDeadline is ScanStream with an upper bound on the gap between
// two events: it returns once no event arrives within timeout of the last one.
func ScanStreamWithDeadline(ctx context.Context, r io.Reader, timeout time.Duration, pending func() bool, onChunk func([]byte)) error {
	return scanEvents(r, newIdleWatch(ctx, timeout, pending), func(ev SSEEvent) bool {
		if len(ev.Data) > 0 {
			onChunk(ev.Data)
		}
		return true
	})
}

// idleWatch bounds how long the scanner may wait for the next line of a stream.
type idleWatch struct {
	ctx     context.Context
	idle    time.Duration
	pending func() bool
	expired atomic.Bool
}

// newIdleWatch returns a watcher, or nil when timeout <= 0 disables the bound.
func newIdleWatch(ctx context.Context, idle time.Duration, pending func() bool) *idleWatch {
	if idle <= 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return &idleWatch{ctx: ctx, idle: idle, pending: pending}
}

// scan returns the next line, or false when the stream is over or the bound
// elapsed.
func (w *idleWatch) scan(scanner *bufio.Scanner, r io.Reader) bool {
	if w.pending != nil && !w.pending() {
		return scanner.Scan()
	}
	if w.ctx.Err() != nil {
		w.expired.Store(true)
		return false
	}
	ctx, cancel := context.WithTimeout(w.ctx, w.idle)
	released := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
		case <-released:
			return
		}
		w.expired.Store(true)
		if c, ok := r.(io.Closer); ok {
			_ = c.Close()
		}
	}()
	scanned := scanner.Scan()
	close(released)
	cancel()
	return scanned
}

// scanEvents is the shared ScanStream body.
func scanEvents(r io.Reader, w *idleWatch, onEvent func(SSEEvent) bool) error {
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 64*1024)
	scanner.Buffer(buf, 10*1024*1024) // Allow lines up to 10MB (tool calls, multimodal data)

	var first []byte
	haveFirst := false
	if w != nil && scanner.Scan() {
		first = append(first[:0], scanner.Bytes()...)
		haveFirst = true
	}

	var dataLines [][]byte
	var event, id string
	emit := func() bool {
		defer func() { event, id = "", "" }()
		if len(dataLines) == 0 {
			return true
		}
		// The overwhelmingly common event carries one `data:` line, so hand
		// its slice through instead of paying bytes.Join for a join of one.
		payload := dataLines[0]
		if len(dataLines) > 1 {
			payload = bytes.Join(dataLines, []byte("\n"))
		}
		dataLines = dataLines[:0]
		if len(payload) == 0 {
			return true // keep-alive: `data:` with empty payload
		}
		return onEvent(SSEEvent{Event: event, ID: id, Data: payload})
	}

	for {
		var line []byte
		switch {
		case haveFirst:
			line, haveFirst = first, false
		case w != nil && w.scan(scanner, r):
			line = scanner.Bytes()
		case w == nil && scanner.Scan():
			line = scanner.Bytes()
		default:
			emit()
			return scanErr(scanner, w)
		}

		// Blank line terminates the current event.
		if len(line) == 0 {
			if !emit() {
				return nil
			}
			continue
		}
		// Comment lines (": keep-alive") are ignored.
		if line[0] == ':' {
			continue
		}
		switch {
		case bytes.HasPrefix(line, []byte("data:")):
			chunk := bytes.TrimPrefix(line, []byte("data:"))
			// Per SSE spec, strip a single optional leading space.
			if len(chunk) > 0 && chunk[0] == ' ' {
				chunk = chunk[1:]
			}
			copied := make([]byte, len(chunk))
			copy(copied, chunk)
			dataLines = append(dataLines, copied)
		case bytes.HasPrefix(line, []byte("event:")):
			event = sseFieldValue(line, "event:")
		case bytes.HasPrefix(line, []byte("id:")):
			id = sseFieldValue(line, "id:")
		}
	}
}

func sseFieldValue(line []byte, prefix string) string {
	value := bytes.TrimPrefix(line, []byte(prefix))
	if len(value) > 0 && value[0] == ' ' {
		value = value[1:]
	}
	return string(value)
}

func scanErr(scanner *bufio.Scanner, w *idleWatch) error {
	err := scanner.Err()
	if err != nil && w != nil && w.expired.Load() {
		return nil
	}
	return err
}
