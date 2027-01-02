// Package webget fetches the small files that a stream is made of, for the
// players of streams from web servers.
package webget

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/net/retry"
)

// ErrTooLarge is wrapped by the error for an answer over Request.Max.
var ErrTooLarge = errors.New("the answer is too large")

// StatusError is a status that the server answered with and that is not worth
// another try.
type StatusError struct {
	StatusCode int
	Status     string
}

func (e *StatusError) Error() string { return "server answered " + e.Status }

// Client fetches with a program's settings.
type Client struct {
	HTTP   *http.Client // nil: http.DefaultClient
	Header http.Header
	Retry  *retry.Options
	Idle   time.Duration // how long the server may say nothing; 0 or less: no limit
}

// Request says what to get: of URL the bytes from Off on, Length of them, or
// all to the end if it is -1. An answer of more than Max bytes is an error.
type Request struct {
	URL              string
	Off, Length, Max int64
	Short            bool // fewer than Length are no error
	// Trace, if set, is told how each try goes: with Start before it, with
	// the number of bytes at each read, and with End after it.
	Trace func(n int)
}

// What Trace is told besides numbers of bytes.
const (
	Start = -1
	End   = -2
)

// maxSkip is how much is read only to get to Request.Off.
const maxSkip = 1 << 30

// Answer is what came.
type Answer struct {
	Data []byte
	From *url.URL    // after redirects
	Head http.Header // of the answer
}

// Get fetches, trying again as Retry says.
func (c *Client) Get(ctx context.Context, q Request) (Answer, error) {
	b := retry.NewBackoff(c.Retry)
	for {
		a, err := c.try(ctx, q)
		if err == nil {
			return a, nil
		}
		if ctx.Err() != nil {
			return Answer{}, ctx.Err()
		}
		if werr := b.Wait(ctx, err); werr != nil {
			return Answer{}, werr
		}
	}
}

func (c *Client) try(ctx context.Context, q Request) (a Answer, err error) {
	if q.Length > q.Max {
		return Answer{}, retry.Permanent(ErrTooLarge)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The clock stops a server that says nothing; every read restarts it.
	var silent atomic.Bool
	var timer *time.Timer
	if c.Idle > 0 {
		timer = time.AfterFunc(c.Idle, func() {
			silent.Store(true)
			cancel()
		})
		defer timer.Stop()
	}
	defer func() {
		if err != nil && silent.Load() {
			err = fmt.Errorf("nothing from the server for %v: %w", c.Idle, os.ErrDeadlineExceeded)
		}
	}()
	if q.Trace != nil {
		q.Trace(Start)
		defer q.Trace(End)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.URL, nil)
	if err != nil {
		return Answer{}, retry.Permanent(err)
	}
	for k, v := range c.Header {
		req.Header[k] = append([]string(nil), v...)
	}
	ranged := q.Length >= 0 || q.Off > 0
	if ranged {
		last := ""
		if q.Length >= 0 {
			last = fmt.Sprint(q.Off + q.Length - 1)
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%s", q.Off, last))
		req.Header.Set("Accept-Encoding", "identity")
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return Answer{}, err
	}
	defer resp.Body.Close()
	if err := retry.ResponseError(resp); err != nil {
		return Answer{}, err
	}
	skip := int64(0)
	switch {
	case resp.StatusCode == http.StatusOK && q.Off <= maxSkip:
		skip = q.Off // a server that sends the whole file
	case resp.StatusCode == http.StatusPartialContent && ranged:
	default:
		return Answer{}, retry.Permanent(&StatusError{StatusCode: resp.StatusCode, Status: resp.Status})
	}
	body := io.Reader(resp.Body)
	if timer != nil || q.Trace != nil {
		body = readFunc(func(p []byte) (int, error) {
			if timer != nil {
				timer.Reset(c.Idle)
			}
			n, err := resp.Body.Read(p)
			if q.Trace != nil && n > 0 {
				q.Trace(n)
			}
			return n, err
		})
	}
	if skip > 0 {
		if _, err := io.CopyN(io.Discard, body, skip); err != nil {
			return Answer{}, noEOF(err)
		}
	}
	if q.Length >= 0 {
		body = io.LimitReader(body, q.Length)
	}
	data, err := io.ReadAll(io.LimitReader(body, q.Max+1))
	switch {
	case err != nil:
		return Answer{}, noEOF(err)
	case int64(len(data)) > q.Max:
		return Answer{}, retry.Permanent(ErrTooLarge)
	case q.Length >= 0 && !q.Short && int64(len(data)) < q.Length:
		return Answer{}, io.ErrUnexpectedEOF
	}
	return Answer{data, resp.Request.URL, resp.Header}, nil
}

type readFunc func(p []byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

func noEOF(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
