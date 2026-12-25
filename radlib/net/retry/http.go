package retry

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// maxRetryAfterLen bounds the Retry-After values parsed; the longest valid
// HTTP-date is 29 bytes.
const maxRetryAfterLen = 64

// ParseRetryAfter parses an HTTP Retry-After header value (RFC 9110,
// section 10.2.3): either a number of seconds or an HTTP-date, which is
// taken relative to now. A date in the past gives zero; a number of
// seconds too large for a time.Duration gives the largest Duration. ok is
// false for an empty, malformed or overlong value.
func ParseRetryAfter(v string, now time.Time) (d time.Duration, ok bool) {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > maxRetryAfterLen {
		return 0, false
	}
	if v[0] >= '0' && v[0] <= '9' {
		for i := 0; i < len(v); i++ {
			if v[i] < '0' || v[i] > '9' {
				return 0, false
			}
		}
		s, err := strconv.ParseInt(v, 10, 64)
		if err != nil || s > math.MaxInt64/int64(time.Second) {
			return math.MaxInt64, true // only a range error is possible here
		}
		return time.Duration(s) * time.Second, true
	}
	t, err := http.ParseTime(v)
	if err != nil {
		return 0, false
	}
	return max(t.Sub(now), 0), true
}

// StatusError is an HTTP response worth retrying, returned by
// [ResponseError]. [Do] waits for RetryAfter, when it is positive, instead
// of the backoff delay.
type StatusError struct {
	// StatusCode is the response's status code, such as 503.
	StatusCode int
	// Status is the response's status line text, such as
	// "503 Service Unavailable". Its words are the server's own, so
	// Error leaves it out.
	Status string
	// RetryAfter is the delay from the response's Retry-After header,
	// zero when it had none (or asked for no wait).
	RetryAfter time.Duration
}

// Error returns "retry: HTTP ", the status code and Go's text for it.
func (e *StatusError) Error() string {
	return strings.TrimSpace(fmt.Sprintf("retry: HTTP %d %s", e.StatusCode, http.StatusText(e.StatusCode)))
}

// ResponseError returns a [*StatusError] for a response whose status says
// the same request may succeed later: 408 Request Timeout, 429 Too Many
// Requests, 500 Internal Server Error, 502 Bad Gateway, 503 Service
// Unavailable and 504 Gateway Timeout. It returns nil for every other
// status, which the caller handles. The Retry-After header is read with
// [ParseRetryAfter] against the system clock. ResponseError does not read
// or close the body. It panics if resp is nil.
//
// Retrying a request that is not idempotent (most POSTs) after a 500, 502
// or 504 may repeat its effect; that choice is the caller's.
func ResponseError(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusRequestTimeout, http.StatusTooManyRequests,
		http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
	default:
		return nil
	}
	e := &StatusError{StatusCode: resp.StatusCode, Status: resp.Status}
	if d, ok := ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now()); ok {
		e.RetryAfter = d
	}
	return e
}
