package sse

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// ErrInvalidField is returned when an event's Type or ID cannot be sent:
// they must not contain line breaks, and the ID must not contain NUL.
var ErrInvalidField = errors.New("sse: event type or ID contains a line break or NUL")

// AppendEvent appends the wire form of ev to b. Data is split into one
// data line per line of text (CRLF, CR and LF all count as line breaks),
// so the receiver reconstructs it with "\n" separators.
func AppendEvent(b []byte, ev Event) ([]byte, error) {
	if strings.ContainsAny(ev.Type, "\r\n") || strings.ContainsAny(ev.ID, "\r\n\x00") {
		return b, ErrInvalidField
	}
	if ev.ID != "" {
		b = append(b, "id: "...)
		b = append(b, ev.ID...)
		b = append(b, '\n')
	}
	if ev.Type != "" && ev.Type != "message" {
		b = append(b, "event: "...)
		b = append(b, ev.Type...)
		b = append(b, '\n')
	}
	if ev.Retry > 0 {
		b = append(b, "retry: "...)
		b = strconv.AppendInt(b, ev.Retry.Milliseconds(), 10)
		b = append(b, '\n')
	}
	data := ev.Data
	for {
		i := strings.IndexAny(data, "\r\n")
		line := data
		if i >= 0 {
			line = data[:i]
		}
		b = append(b, "data: "...)
		b = append(b, line...)
		b = append(b, '\n')
		if i < 0 {
			break
		}
		if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			i++
		}
		data = data[i+1:]
	}
	return append(b, '\n'), nil
}

// Writer sends events on an HTTP response. It is safe for concurrent use.
type Writer struct {
	mu  sync.Mutex
	w   io.Writer
	rc  *http.ResponseController
	buf []byte
}

// NewWriter starts an event stream on w: it sets Content-Type:
// text/event-stream and Cache-Control: no-cache, writes the 200 status
// and flushes. It fails if w cannot flush (some middleware hides
// http.Flusher).
func NewWriter(w http.ResponseWriter) (*Writer, error) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no") // ask nginx-style proxies not to buffer
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	if err := rc.Flush(); err != nil {
		return nil, err
	}
	return &Writer{w: w, rc: rc}, nil
}

// NewStreamWriter returns a Writer over any io.Writer, flushing nothing.
// Use it to produce event-stream text outside net/http.
func NewStreamWriter(w io.Writer) *Writer { return &Writer{w: w} }

// Send writes one event and flushes it to the client.
func (w *Writer) Send(ev Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	b, err := AppendEvent(w.buf[:0], ev)
	if err != nil {
		return err
	}
	w.buf = b
	return w.write(b)
}

// Comment writes a comment line, which clients ignore. Sending one every
// 15 to 30 seconds keeps idle connections from being closed by proxies.
func (w *Writer) Comment(text string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	b := w.buf[:0]
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\r' || r == '\n' }) {
		b = append(b, ':')
		b = append(b, line...)
		b = append(b, '\n')
	}
	if len(b) == 0 {
		b = append(b, ":\n"...)
	}
	w.buf = b
	return w.write(b)
}

func (w *Writer) write(b []byte) error {
	if _, err := w.w.Write(b); err != nil {
		return err
	}
	if w.rc != nil {
		return w.rc.Flush()
	}
	return nil
}
