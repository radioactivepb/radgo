// Package sse implements Server-Sent Events: the text/event-stream format
// and the EventSource processing model from the WHATWG HTML Standard
// (section 9.2).
//
// There are three parts:
//
//   - Decoder parses an event stream from any io.Reader, following the
//     spec's parsing rules exactly (BOM, CR/LF/CRLF line ends, field rules,
//     the last event ID, and discarding a trailing incomplete event).
//   - Client is an EventSource: it connects over net/http, delivers events,
//     and reconnects after network errors with Last-Event-ID and the
//     server's retry delay.
//   - Writer sends events from an http.Handler, flushing each one.
//
// A minimal client:
//
//	c := &sse.Client{}
//	err := c.Stream(ctx, "https://example.com/events", func(ev sse.Event) error {
//		fmt.Println(ev.Type, ev.Data)
//		return nil
//	})
//
// A minimal server handler:
//
//	func handler(w http.ResponseWriter, r *http.Request) {
//		sw, err := sse.NewWriter(w)
//		if err != nil {
//			http.Error(w, err.Error(), 500)
//			return
//		}
//		sw.Send(sse.Event{Data: "hello"})
//	}
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package sse

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/text/textenc"
)

// Event is one dispatched event.
type Event struct {
	// Type is the event type; the decoder reports "message" when the
	// stream gave none. Writer omits the event field when Type is "" or
	// "message".
	Type string
	// Data is the event data. Multiple data lines are joined with "\n".
	Data string
	// ID is the last event ID in effect when the event was dispatched.
	// It persists across events until the stream sets another one.
	ID string
	// Retry is the reconnection time the stream set while this event was
	// being read, or 0. Writer sends it when non-zero.
	Retry time.Duration
}

// Decoder reads events from a text/event-stream body.
type Decoder struct {
	r       *bufio.Reader
	started bool
	cr      bool // previous line ended in CR; skip a following LF

	data      strings.Builder
	hasData   bool
	typ       string
	idBuf     string
	lastID    string
	retry     time.Duration
	maxLine   int
	maxEvent  int
	lineBuf   []byte
	err       error
	retrySeen bool
}

// NewDecoder returns a decoder reading from r.
func NewDecoder(r io.Reader) *Decoder {
	return &Decoder{r: bufio.NewReaderSize(r, 4096), maxLine: DefaultMaxLineLength, maxEvent: DefaultMaxEventSize}
}

// SetLastEventID sets the initial last event ID, as a reconnecting client
// does with the ID it sent in Last-Event-ID.
func (d *Decoder) SetLastEventID(id string) { d.idBuf, d.lastID = id, id }

// LastEventID returns the last event ID string of the stream so far.
func (d *Decoder) LastEventID() string { return d.lastID }

// DefaultMaxLineLength is the line length limit, in bytes, of a new
// Decoder and of SetMaxLineLength(0) (1 MiB).
const DefaultMaxLineLength = 1 << 20

// SetMaxLineLength bounds a single line, in bytes. A longer line is
// ErrLineTooLong, so a hostile server cannot grow one line without limit.
// Zero means DefaultMaxLineLength. A negative value means no limit, for
// trusted servers only: a server can then make the Decoder buffer one
// line until memory runs out.
func (d *Decoder) SetMaxLineLength(n int) {
	if n == 0 {
		n = DefaultMaxLineLength
	}
	d.maxLine = n
}

// DefaultMaxEventSize is the limit, in bytes, on one event's data of a
// new Decoder and of SetMaxEventSize(0) (16 MiB).
const DefaultMaxEventSize = 16 << 20

// SetMaxEventSize bounds one event's data, in bytes, counting the
// newlines that join its data lines. More is ErrTooLarge, so a hostile
// server cannot grow one event without limit through many short lines.
// Zero means DefaultMaxEventSize. A negative value means no limit, for
// trusted servers only.
func (d *Decoder) SetMaxEventSize(n int) {
	if n == 0 {
		n = DefaultMaxEventSize
	}
	d.maxEvent = n
}

// ErrTooLarge is returned when an event's data exceeds the decoder's
// limit (see SetMaxEventSize). ErrLineTooLong also matches it.
var ErrTooLarge = errors.New("sse: event too large")

// ErrLineTooLong is returned when a line exceeds the decoder's limit. It
// matches ErrTooLarge.
var ErrLineTooLong error = lineTooLong{}

type lineTooLong struct{}

func (lineTooLong) Error() string { return "sse: line too long" }
func (lineTooLong) Unwrap() error { return ErrTooLarge }

// readLine returns the next line without its terminator. At end of input
// it returns io.EOF, discarding an unterminated last line as the spec
// requires (an incomplete event is never dispatched).
func (d *Decoder) readLine() (string, error) {
	d.lineBuf = d.lineBuf[:0]
	for {
		b, err := d.r.ReadByte()
		if err != nil {
			return "", err
		}
		if d.cr {
			d.cr = false
			if b == '\n' {
				continue
			}
		}
		switch b {
		case '\n':
			return d.decode(), nil
		case '\r':
			d.cr = true
			return d.decode(), nil
		}
		d.lineBuf = append(d.lineBuf, b)
		if d.maxLine >= 0 && len(d.lineBuf) > d.maxLine {
			return "", ErrLineTooLong
		}
	}
}

// decode turns the line bytes into a string, replacing invalid UTF-8 and
// stripping the BOM at the start of the stream.
func (d *Decoder) decode() string {
	b := d.lineBuf
	if !d.started {
		d.started = true
		b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	}
	if utf8.Valid(b) {
		return string(b)
	}
	// WHATWG UTF-8 decode: one U+FFFD per maximal invalid subpart. Line
	// terminators are ASCII and never part of a sequence, so decoding
	// line by line equals decoding the whole stream.
	return textenc.UTF8DecodeWithoutBOM(b)
}

// Next returns the next event. It returns io.EOF at the end of the
// stream; an event still being read at that point is dropped.
func (d *Decoder) Next() (Event, error) {
	if d.err != nil {
		return Event{}, d.err
	}
	for {
		line, err := d.readLine()
		if err != nil {
			// The BOM check applies to the first bytes even if no line
			// completed; nothing more to do.
			d.err = err
			return Event{}, err
		}
		if line == "" {
			// Dispatch.
			d.lastID = d.idBuf
			if !d.hasData {
				d.typ = ""
				continue
			}
			ev := Event{Type: d.typ, Data: d.data.String(), ID: d.lastID}
			if ev.Type == "" {
				ev.Type = "message"
			}
			if d.retrySeen {
				ev.Retry = d.retry
				d.retrySeen = false
			}
			d.data.Reset()
			d.hasData = false
			d.typ = ""
			return ev, nil
		}
		if line[0] == ':' {
			continue
		}
		field, value := line, ""
		if i := strings.IndexByte(line, ':'); i >= 0 {
			field, value = line[:i], line[i+1:]
			value = strings.TrimPrefix(value, " ")
		}
		switch field {
		case "event":
			d.typ = value
		case "data":
			n := d.data.Len() + len(value)
			if d.hasData {
				n++ // the joining newline
			}
			if d.maxEvent >= 0 && n > d.maxEvent {
				d.err = ErrTooLarge
				return Event{}, ErrTooLarge
			}
			if d.hasData {
				d.data.WriteByte('\n')
			}
			d.data.WriteString(value)
			d.hasData = true
		case "id":
			if !strings.ContainsRune(value, 0) {
				d.idBuf = value
			}
		case "retry":
			if value != "" && allDigits(value) {
				ms := int64(0)
				for i := 0; i < len(value); i++ {
					if ms > (1<<62)/10 {
						ms = 1 << 62
						break
					}
					ms = ms*10 + int64(value[i]-'0')
				}
				if ms > int64(1<<63-1)/int64(time.Millisecond) {
					ms = int64(1<<63-1) / int64(time.Millisecond)
				}
				d.retry = time.Duration(ms) * time.Millisecond
				d.retrySeen = true
			}
		}
	}
}

// Retry returns the most recent reconnection time the stream set, or 0.
func (d *Decoder) Retry() time.Duration { return d.retry }

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
