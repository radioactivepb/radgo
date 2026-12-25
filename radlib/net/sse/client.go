package sse

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/redact"
)

// Client is an EventSource: it opens an event stream and keeps it open,
// reconnecting after network errors as the HTML Standard describes. The
// zero value is usable. Stream updates LastEventID, so a Client runs one
// Stream at a time; set its other fields before the first Stream.
type Client struct {
	// HTTPClient sends the requests. Default http.DefaultClient. Redirects
	// are followed as the client's CheckRedirect allows.
	HTTPClient *http.Client
	// Header is added to every request (for example Authorization).
	Header http.Header
	// LastEventID is sent as Last-Event-ID on the first request. It is
	// updated as events arrive, so a later Stream call resumes.
	LastEventID string
	// Retry is the reconnection delay until the server sets one with a
	// retry field. Default 3s.
	Retry time.Duration
	// OnReconnect, if set, is called with the error that ended the
	// connection and the delay before the next attempt.
	OnReconnect func(err error, delay time.Duration)
	// MaxLineLength bounds one line of the stream, in bytes. Zero means
	// DefaultMaxLineLength. A negative value means no limit, for trusted
	// servers only: a server can then make the client buffer one line
	// until memory runs out.
	MaxLineLength int
	// MaxEventSize bounds one event's data, in bytes (see
	// Decoder.SetMaxEventSize). Zero means DefaultMaxEventSize. A
	// negative value means no limit, for trusted servers only.
	MaxEventSize int
	// MaxTooLargeRetries bounds how many times in a row Stream reconnects
	// after a connection that ended with ErrTooLarge (a line or event
	// over the limits above) while making no progress. A server that
	// resends the same oversized event on every connection would
	// otherwise be reconnected to forever. Zero means
	// DefaultMaxTooLargeRetries. A negative value means no limit.
	//
	// A connection makes progress when it moves the last event ID. On a
	// stream that carries no event IDs (LastEventID is "" before and
	// after the connection) a connection that delivered at least one
	// event to fn also counts as progress, because Stream cannot tell
	// fresh events from a replayed prefix there; such a stream never
	// gives up while each connection delivers something.
	//
	// Every connection in a row that ends with ErrTooLarge doubles the
	// reconnect delay (up to 64 times the retry delay), progress or not,
	// unless it moved the last event ID; a connection that ends any
	// other way resets the delay.
	MaxTooLargeRetries int
}

// DefaultMaxTooLargeRetries is the default for
// Client.MaxTooLargeRetries.
const DefaultMaxTooLargeRetries = 3

// ResponseError is returned when the server answers with something other
// than a 200 text/event-stream response. Per the spec this ends the
// stream for good; the client does not reconnect. A 204 No Content is the
// standard way for a server to tell clients to stop.
type ResponseError struct {
	StatusCode  int
	ContentType string
}

// Error returns the error message.
func (e *ResponseError) Error() string {
	if e.StatusCode != http.StatusOK {
		return fmt.Sprintf("sse: server returned %d %s", e.StatusCode, http.StatusText(e.StatusCode))
	}
	return fmt.Sprintf("sse: unexpected Content-Type %q", e.ContentType)
}

// Stream connects to url and calls fn for each event until ctx is done,
// fn returns an error, or the server ends the stream with a non-200 or
// non-event-stream response. Network errors and the end of a response
// body lead to a reconnect after the retry delay, with Last-Event-ID set
// when an ID is known. Stream returns ctx.Err(), fn's error, a
// *ResponseError, or, after more than MaxTooLargeRetries connections in a
// row end with an oversized line or event and make no progress (see
// MaxTooLargeRetries), that error (which matches ErrTooLarge).
func (c *Client) Stream(ctx context.Context, url string, fn func(Event) error) error {
	hc := c.HTTPClient
	if hc == nil {
		hc = http.DefaultClient
	}
	retry := c.Retry
	if retry <= 0 {
		retry = 3 * time.Second
	}
	maxTooLarge := c.MaxTooLargeRetries
	if maxTooLarge == 0 {
		maxTooLarge = DefaultMaxTooLargeRetries
	}
	tooLarge := 0 // connections in a row ended by ErrTooLarge, no progress
	backoff := 0  // connections in a row ended by ErrTooLarge, no new ID
	for {
		startID := c.LastEventID
		delivered := 0
		err, permanent := c.once(ctx, hc, url, fn, &retry, &delivered)
		if permanent {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		delay := retry
		switch {
		case !errors.Is(err, ErrTooLarge) || c.LastEventID != startID:
			tooLarge, backoff = 0, 0
		default:
			backoff++
			if startID == "" && c.LastEventID == "" && delivered > 0 {
				// No IDs on this stream: delivering events is the only
				// progress we can see. Don't give up, but keep backing
				// off, as a replayed prefix looks the same.
				tooLarge = 0
			} else {
				tooLarge++
				if maxTooLarge > 0 && tooLarge > maxTooLarge {
					return err
				}
			}
			delay = retry << min(backoff, 6)
			if delay < retry { // overflow
				delay = retry
			}
		}
		if c.OnReconnect != nil {
			c.OnReconnect(err, delay)
		}
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// once runs one connection. permanent reports an error that must not
// lead to a reconnect. *delivered counts the events passed to fn.
func (c *Client) once(ctx context.Context, hc *http.Client, url string, fn func(Event) error, retry *time.Duration, delivered *int) (err error, permanent bool) {
	if _, err := redact.Parse(url); err != nil {
		return err, true
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err, true
	}
	for k, vs := range c.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-store")
	if c.LastEventID != "" {
		req.Header.Set("Last-Event-ID", c.LastEventID)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err, false
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	mt, _, _ := mime.ParseMediaType(ct)
	if resp.StatusCode != http.StatusOK || !strings.EqualFold(mt, "text/event-stream") {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return &ResponseError{StatusCode: resp.StatusCode, ContentType: ct}, true
	}
	d := NewDecoder(resp.Body)
	d.SetMaxLineLength(c.MaxLineLength)
	d.SetMaxEventSize(c.MaxEventSize)
	d.SetLastEventID(c.LastEventID)
	for {
		ev, err := d.Next()
		if r := d.Retry(); r > 0 {
			*retry = r
		}
		c.LastEventID = d.LastEventID()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return err, false
		}
		*delivered++
		if err := fn(ev); err != nil {
			return err, true
		}
	}
}
