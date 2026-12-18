package retry_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"git.radon.win/radon/radlib-go/v2/net/retry"
)

func ExampleDo() {
	calls := 0
	err := retry.Do(context.Background(), &retry.Options{Initial: time.Millisecond}, func(ctx context.Context) error {
		calls++
		if calls < 3 {
			return errors.New("connection refused")
		}
		return nil
	})
	fmt.Println(calls, err)
	// Output: 3 <nil>
}

func ExampleResponseError() {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits++; hits == 1 {
			w.Header().Set("Retry-After", "0")
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, "hello")
	}))
	defer srv.Close()

	var body string
	err := retry.Do(context.Background(), &retry.Options{Initial: time.Millisecond}, func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
		if err != nil {
			return retry.Permanent(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if err := retry.ResponseError(resp); err != nil {
			fmt.Println("retrying:", err)
			return err
		}
		b, err := io.ReadAll(resp.Body)
		body = string(b)
		return err
	})
	fmt.Println(body, err)
	// Output:
	// retrying: retry: HTTP 503 Service Unavailable
	// hello <nil>
}

func ExampleBackoff() {
	// A reconnect loop: Wait after each failure, Reset after a success.
	// Rand is fixed here so the delays printed are the jitter ceilings'
	// midpoints.
	b := retry.NewBackoff(&retry.Options{
		Initial:     time.Second,
		Max:         10 * time.Second,
		MaxAttempts: -1,
		Rand:        func() float64 { return 0.5 },
	})
	for range 6 {
		d, _ := b.Next(errors.New("disconnected"))
		fmt.Println(d)
	}
	b.Reset()
	d, _ := b.Next(nil)
	fmt.Println("after reset:", d)
	// Output:
	// 500ms
	// 1s
	// 2s
	// 4s
	// 5s
	// 5s
	// after reset: 500ms
}

func ExampleLimiter() {
	l := retry.NewLimiter(1, 3, nil) // 1 request per second, bursts of 3
	for range 4 {
		fmt.Println(l.Allow())
	}
	// Output:
	// true
	// true
	// true
	// false
}

func ExampleNewReader() {
	// Cap a copy at 1 MiB/s, in pieces of up to 64 KiB.
	l := retry.NewLimiter(1<<20, 64<<10, nil)
	r := retry.NewReader(context.Background(), strings.NewReader("a small download"), l)
	n, err := io.Copy(io.Discard, r)
	fmt.Println(n, err)
	// Output: 16 <nil>
}
