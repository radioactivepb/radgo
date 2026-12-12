package sse

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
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
}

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
// when an ID is known. Stream returns ctx.Err(), fn's error, or a
// *ResponseError.
func (c *Client) Stream(ctx context.Context, url string, fn func(Event) error) error {
	hc := c.HTTPClient
	if hc == nil {
		hc = http.DefaultClient
	}
	retry := c.Retry
	if retry <= 0 {
		retry = 3 * time.Second
	}
	for {
		err, permanent := c.once(ctx, hc, url, fn, &retry)
		if permanent {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if c.OnReconnect != nil {
			c.OnReconnect(err, retry)
		}
		t := time.NewTimer(retry)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// once runs one connection. permanent reports an error that must not
// lead to a reconnect.
func (c *Client) once(ctx context.Context, hc *http.Client, url string, fn func(Event) error, retry *time.Duration) (err error, permanent bool) {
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
		if err := fn(ev); err != nil {
			return err, true
		}
	}
}
