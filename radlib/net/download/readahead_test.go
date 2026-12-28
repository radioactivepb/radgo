package download_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/download"
	"git.radon.win/radon/radgo/radlib/net/retry"
)

// ranges serves data and counts the requests for each first byte. stall,
// if not nil, is called before the answer to a request.
type ranges struct {
	data  []byte
	stall func(w http.ResponseWriter, r *http.Request, first int, try int) bool

	mu    sync.Mutex
	tries map[int]int
}

func (s *ranges) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a, _, _ := strings.Cut(strings.TrimPrefix(r.Header.Get("Range"), "bytes="), "-")
	first, _ := strconv.Atoi(a)
	s.mu.Lock()
	if s.tries == nil {
		s.tries = map[int]int{}
	}
	s.tries[first]++
	try := s.tries[first]
	s.mu.Unlock()
	if s.stall != nil && s.stall(w, r, first, try) {
		return
	}
	http.ServeContent(w, r, "f", time.Unix(1e9, 0), bytes.NewReader(s.data))
}

func (s *ranges) asked(first int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tries[first]
}

func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i>>10)
	}
	return b
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for range 500 {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("never: " + what)
}

func TestReaderReadAhead(t *testing.T) {
	const bs = 1024
	s := &ranges{data: pattern(20*bs + 100)}
	srv := httptest.NewServer(s)
	defer srv.Close()
	r, err := download.NewReader(context.Background(), srv.URL, &download.ReaderOptions{BlockSize: bs, CacheBlocks: 8, ReadAhead: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	// The first read asks for the three blocks after it.
	p := make([]byte, 10)
	if _, err := r.ReadAt(p, 0); err != nil {
		t.Fatal(err)
	}
	eventually(t, "blocks 1 to 3", func() bool { return s.asked(bs) == 1 && s.asked(2*bs) == 1 && s.asked(3*bs) == 1 })
	if s.asked(4*bs) != 0 {
		t.Error("read too far ahead")
	}
	// A jump does not, until the reads go on from there.
	if _, err := r.ReadAt(p, 10*bs); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if s.asked(11*bs) != 0 {
		t.Error("read ahead after a jump")
	}
	if _, err := r.ReadAt(p, 11*bs); err != nil {
		t.Fatal(err)
	}
	eventually(t, "blocks 12 to 14", func() bool { return s.asked(12*bs) == 1 && s.asked(14*bs) == 1 })

	// Reading the file through gives its bytes, the last short block too,
	// and asks for nothing past the end.
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, s.data) {
		t.Fatal(len(got), err)
	}
	if s.asked(21*bs) != 0 {
		t.Error("asked past the end")
	}
}

func TestReaderReadAheadClose(t *testing.T) {
	release := make(chan struct{})
	s := &ranges{data: pattern(8192), stall: func(w http.ResponseWriter, r *http.Request, first, try int) bool {
		if first > 0 {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return true
		}
		return false
	}}
	srv := httptest.NewServer(s)
	defer srv.Close()
	defer close(release)
	r, err := download.NewReader(context.Background(), srv.URL, &download.ReaderOptions{BlockSize: 1024, ReadAhead: 100, CacheBlocks: 4})
	if err != nil {
		t.Fatal(err)
	}
	p := make([]byte, 10)
	if _, err := r.ReadAt(p, 0); err != nil {
		t.Fatal(err)
	}
	// ReadAhead is held below CacheBlocks.
	eventually(t, "three blocks ahead", func() bool { return s.asked(3*1024) == 1 })
	if s.asked(4*1024) != 0 {
		t.Error("read too far ahead")
	}
	done := make(chan error, 1)
	go func() {
		_, err := r.ReadAt(p, 1024)
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	r.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Error("read after Close")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not stop the read")
	}
}

func TestReaderIdleTimeout(t *testing.T) {
	fast := &retry.Options{Initial: time.Millisecond, Max: time.Millisecond, MaxAttempts: 3}
	// The first try of block 0 gets no answer, that of block 1 half of one.
	s := &ranges{data: pattern(4096)}
	s.stall = func(w http.ResponseWriter, r *http.Request, first, try int) bool {
		if try > 1 {
			return false
		}
		if first == 1024 {
			w.Header().Set("Content-Range", "bytes 1024-2047/4096")
			w.Header().Set("Last-Modified", time.Unix(1e9, 0).UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(s.data[1024:1500])
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
		return true
	}
	srv := httptest.NewServer(s)
	defer srv.Close()
	r, err := download.NewReader(context.Background(), srv.URL, &download.ReaderOptions{BlockSize: 1024, IdleTimeout: 200 * time.Millisecond, Retry: fast})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, s.data) {
		t.Fatal(len(got), err)
	}
	if s.asked(0) != 2 || s.asked(1024) != 2 {
		t.Errorf("tries: %d, %d", s.asked(0), s.asked(1024))
	}

	// A server that stays silent ends the tries.
	s.stall = func(w http.ResponseWriter, r *http.Request, first, try int) bool {
		<-r.Context().Done()
		return true
	}
	_, err = download.NewReader(context.Background(), srv.URL, &download.ReaderOptions{IdleTimeout: 50 * time.Millisecond, Retry: fast})
	if !errors.Is(err, os.ErrDeadlineExceeded) || !errors.Is(err, retry.ErrExhausted) {
		t.Errorf("silent server: %v", err)
	}
}

// A server that refuses a block read ahead is not asked for it again with
// every read.
func TestReaderReadAheadRefused(t *testing.T) {
	s := &ranges{data: pattern(4096), stall: func(w http.ResponseWriter, r *http.Request, first, try int) bool {
		if first == 1024 {
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		return false
	}}
	srv := httptest.NewServer(s)
	defer srv.Close()
	r, err := download.NewReader(context.Background(), srv.URL, &download.ReaderOptions{BlockSize: 1024, ReadAhead: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	p := make([]byte, 1)
	for off := range int64(200) {
		if _, err := r.ReadAt(p, off); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Microsecond)
	}
	eventually(t, "the refused request", func() bool { return s.asked(1024) > 0 })
	time.Sleep(50 * time.Millisecond)
	if n := s.asked(1024); n > 2 {
		t.Errorf("asked %d times", n)
	}
	var status *download.StatusError
	if _, err := r.ReadAt(p, 1024); !errors.As(err, &status) || status.StatusCode != http.StatusForbidden {
		t.Error(err)
	}
}
