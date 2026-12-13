package httpcache

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type closerStore struct {
	MemoryStore
	closes atomic.Int32
}

func (s *closerStore) Close() error {
	s.closes.Add(1)
	return errors.New("store closed")
}

// closeBase answers every GET with a fresh-for-1s, stale-while-revalidate
// response. A conditional request blocks until its context is done and
// then reports the error, so a background revalidation is in flight until
// Close cancels it.
type closeBase struct {
	now     func() time.Time
	idle    atomic.Int32
	condIn  chan struct{}
	condOut atomic.Int32
}

func (b *closeBase) CloseIdleConnections() { b.idle.Add(1) }

func (b *closeBase) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("If-None-Match") != "" {
		b.condIn <- struct{}{}
		<-r.Context().Done()
		b.condOut.Add(1)
		return nil, r.Context().Err()
	}
	h := http.Header{}
	h.Set("Cache-Control", "max-age=1, stale-while-revalidate=60")
	h.Set("ETag", `"v1"`)
	h.Set("Date", b.now().UTC().Format(http.TimeFormat))
	return &http.Response{StatusCode: 200, Header: h, Request: r, ContentLength: -1,
		Body: io.NopCloser(strings.NewReader("body"))}, nil
}

func getBody(t *testing.T, tr *Transport, url string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// TestTransportClose (#150): Close cancels and waits for a background
// revalidation, calls CloseIdleConnections, closes a Store that is an
// io.Closer, stops Store writes, and makes RoundTrip return ErrClosed.
func TestTransportClose(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time { return now }
	base := &closeBase{now: clock, condIn: make(chan struct{}, 1)}
	store := &closerStore{}
	tr := &Transport{Base: base, Store: store, Now: clock}

	resp := getBody(t, tr, "http://example.com/a")
	io.ReadAll(resp.Body)
	resp.Body.Close()
	now = now.Add(5 * time.Second)
	// Stale: served from the store, revalidated in the background.
	resp = getBody(t, tr, "http://example.com/a")
	io.ReadAll(resp.Body)
	resp.Body.Close()
	<-base.condIn // the revalidation is blocked in Base

	// A response whose body is read after Close is not stored.
	late := getBody(t, tr, "http://example.com/b")

	if err := tr.Close(); err == nil || err.Error() != "store closed" {
		t.Fatalf("Close: %v, want the Store's Close error", err)
	}
	if base.condOut.Load() != 1 {
		t.Fatal("Close returned before the background revalidation ended")
	}
	if base.idle.Load() != 1 || store.closes.Load() != 1 {
		t.Fatalf("CloseIdleConnections %d, Store.Close %d; want 1, 1", base.idle.Load(), store.closes.Load())
	}
	io.ReadAll(late.Body)
	late.Body.Close()
	if _, _, err := store.Get("http://example.com/b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("body read after Close was stored: %v", err)
	}
	if _, _, err := store.Get("http://example.com/a"); err != nil {
		t.Fatalf("caller's Store emptied: %v", err)
	}

	req, _ := http.NewRequest("GET", "http://example.com/a", nil)
	if _, err := tr.RoundTrip(req); err != ErrClosed {
		t.Fatalf("RoundTrip after Close: %v, want ErrClosed", err)
	}
	if err := tr.Close(); err != nil || store.closes.Load() != 1 {
		t.Fatalf("second Close: %v, Store.Close %d", err, store.closes.Load())
	}
}

// TestTransportCloseDefaultStore: Close empties the MemoryStore the
// Transport made for itself, and a zero Transport can be closed unused.
func TestTransportCloseDefaultStore(t *testing.T) {
	if err := (&Transport{Base: roundTripFunc(nil)}).Close(); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	base := &closeBase{now: func() time.Time { return now }}
	tr := &Transport{Base: base, Now: base.now}
	resp := getBody(t, tr, "http://example.com/a")
	io.ReadAll(resp.Body)
	resp.Body.Close()
	ms := tr.Store.(*MemoryStore)
	if _, _, err := ms.Get("http://example.com/a"); err != nil {
		t.Fatalf("not stored: %v", err)
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ms.Get("http://example.com/a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("default store kept its entries: %v", err)
	}
}
