package download

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// readerOpen opens a Reader on url with small blocks and fast retries.
func readerOpen(t *testing.T, url string, block, cache int) *Reader {
	t.Helper()
	r, err := NewReader(context.Background(), url, &ReaderOptions{BlockSize: block, CacheBlocks: cache, Retry: downloadFastRetry})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// readerRanges returns the Range headers the server got.
func readerRanges(s *downloadServer) []string {
	var out []string
	for _, h := range s.requestHeaders() {
		out = append(out, h.Get("Range"))
	}
	return out
}

func TestReaderReadAt(t *testing.T) {
	data := downloadData(10_000)
	s := &downloadServer{data: data, etag: `"v1"`}
	r := readerOpen(t, downloadStart(t, s), 1000, 4)
	if r.Size() != int64(len(data)) {
		t.Fatalf("Size %d, want %d", r.Size(), len(data))
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		off := rng.IntN(len(data))
		n := rng.IntN(3000)
		p := make([]byte, n)
		got, err := r.ReadAt(p, int64(off))
		want := min(n, len(data)-off)
		if got != want || !bytes.Equal(p[:got], data[off:off+want]) {
			t.Fatalf("ReadAt(%d bytes, %d) = %d, %v; want %d bytes", n, off, got, err, want)
		}
		if (want < n) != (err == io.EOF) || (want == n && err != nil) {
			t.Fatalf("ReadAt(%d bytes, %d): err %v", n, off, err)
		}
	}
	if n, err := r.ReadAt(make([]byte, 1), int64(len(data))); n != 0 || err != io.EOF {
		t.Errorf("at the end: %d, %v", n, err)
	}
	if _, err := r.ReadAt(make([]byte, 1), -1); err == nil {
		t.Error("negative offset accepted")
	}
	for _, h := range s.requestHeaders()[1:] {
		if h.Get("If-Range") != `"v1"` || h.Get("Accept-Encoding") != "identity" {
			t.Fatalf("request header %v", h)
		}
	}
	if h := s.requestHeaders()[0]; h.Get("If-Range") != "" {
		t.Errorf("first request has If-Range %q", h.Get("If-Range"))
	}
}

func TestReaderCache(t *testing.T) {
	s := &downloadServer{data: downloadData(5000), etag: `"v1"`}
	r := readerOpen(t, downloadStart(t, s), 1000, 2)
	p := make([]byte, 10)
	for _, off := range []int64{5, 1005, 1500, 2005, 1005, 5} {
		if _, err := r.ReadAt(p, off); err != nil {
			t.Fatal(err)
		}
	}
	// Block 0 came with the first request; 1 and 2 fill the cache and
	// push 0 out, so 0 is asked for again.
	want := []string{"bytes=0-999", "bytes=1000-1999", "bytes=2000-2999", "bytes=0-999"}
	if got := readerRanges(s); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("ranges %q, want %q", got, want)
	}
}

func TestReaderReadSeek(t *testing.T) {
	data := downloadData(2500)
	s := &downloadServer{data: data, lastModified: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	r := readerOpen(t, downloadStart(t, s), 1000, 0)
	all, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(all, data) {
		t.Fatalf("ReadAll: %d bytes, %v", len(all), err)
	}
	if pos, err := r.Seek(-100, io.SeekEnd); err != nil || pos != 2400 {
		t.Fatalf("Seek end: %d, %v", pos, err)
	}
	if pos, err := r.Seek(-400, io.SeekCurrent); err != nil || pos != 2000 {
		t.Fatalf("Seek current: %d, %v", pos, err)
	}
	rest, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(rest, data[2000:]) {
		t.Fatalf("after Seek: %d bytes, %v", len(rest), err)
	}
	if _, err := r.Seek(-1, io.SeekStart); err == nil {
		t.Error("negative Seek accepted")
	}
	// Without the guard these wrapped to a negative offset.
	if _, err := r.Seek(math.MaxInt64, io.SeekEnd); err == nil || !strings.Contains(err.Error(), "overflow") {
		t.Errorf("Seek past MaxInt64 from the end: %v", err)
	}
	if _, err := r.Seek(math.MaxInt64, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Seek(1, io.SeekCurrent); err == nil || !strings.Contains(err.Error(), "overflow") {
		t.Errorf("Seek past MaxInt64 from the current offset: %v", err)
	}
	if _, err := r.Seek(5000, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if n, err := r.Read(make([]byte, 5)); n != 0 || err != io.EOF {
		t.Errorf("Read past the end: %d, %v", n, err)
	}
	sec := io.NewSectionReader(r, 990, 20)
	if got, err := io.ReadAll(sec); err != nil || !bytes.Equal(got, data[990:1010]) {
		t.Errorf("SectionReader: %v", err)
	}
	for _, h := range s.requestHeaders()[1:] {
		if h.Get("If-Range") != s.lastModified.Format(http.TimeFormat) {
			t.Fatalf("If-Range %q", h.Get("If-Range"))
		}
	}
}

func TestReaderConcurrent(t *testing.T) {
	data := downloadData(8000)
	s := &downloadServer{data: data, etag: `"v1"`}
	r := readerOpen(t, downloadStart(t, s), 500, 32)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := make([]byte, 700)
			for i := range 30 {
				off := int64((g*977 + i*331) % (len(data) - len(p)))
				if n, err := r.ReadAt(p, off); n != len(p) || err != nil || !bytes.Equal(p, data[off:off+int64(n)]) {
					t.Errorf("ReadAt %d: %d, %v", off, n, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, rg := range readerRanges(s) {
		if seen[rg] {
			t.Errorf("%s fetched twice", rg)
		}
		seen[rg] = true
	}
}

func TestReaderChanged(t *testing.T) {
	for _, c := range []struct {
		name string
		s    *downloadServer
		edit func(s *downloadServer)
	}{
		{"etag", &downloadServer{data: downloadData(3000), etag: `"v1"`}, func(s *downloadServer) { s.etag = `"v2"` }},
		{"last-modified", &downloadServer{data: downloadData(3000), lastModified: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
			func(s *downloadServer) { s.lastModified = s.lastModified.Add(time.Hour) }},
		{"size only", &downloadServer{data: downloadData(3000)}, func(s *downloadServer) { s.data = downloadData(3500) }},
		{"shorter", &downloadServer{data: downloadData(3000)}, func(s *downloadServer) { s.data = downloadData(1500) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := readerOpen(t, downloadStart(t, c.s), 1000, 0)
			c.s.mu.Lock()
			c.edit(c.s)
			c.s.mu.Unlock()
			if _, err := r.ReadAt(make([]byte, 10), 2000); !errors.Is(err, ErrChanged) {
				t.Fatalf("err %v, want ErrChanged", err)
			}
			if _, err := r.ReadAt(make([]byte, 10), 0); err != nil {
				t.Fatalf("cached block: %v", err)
			}
		})
	}
}

func TestReaderOpenErrors(t *testing.T) {
	s := &downloadServer{data: downloadData(3000), ignoreRange: true}
	if _, err := NewReader(context.Background(), downloadStart(t, s), &ReaderOptions{BlockSize: 1000}); !errors.Is(err, ErrNoRange) {
		t.Errorf("server without ranges: %v", err)
	}
	s = &downloadServer{statuses: []int{http.StatusNotFound}}
	var se *StatusError
	if _, err := NewReader(context.Background(), downloadStart(t, s), nil); !errors.As(err, &se) || se.StatusCode != 404 {
		t.Errorf("404: %v", err)
	}
	unknown := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Range", "bytes 0-9/*")
		w.WriteHeader(http.StatusPartialContent)
		w.Write(make([]byte, 10))
	}))
	defer unknown.Close()
	if _, err := NewReader(context.Background(), unknown.URL, &ReaderOptions{BlockSize: 10}); !errors.Is(err, ErrNoRange) {
		t.Errorf("unknown size: %v", err)
	}
	for _, o := range []ReaderOptions{{BlockSize: -1}, {BlockSize: MaxBlockSize + 1}, {CacheBlocks: -1}, {BlockSize: MaxBlockSize, CacheBlocks: 17}} {
		if _, err := NewReader(context.Background(), "http://127.0.0.1:1/", &o); err == nil {
			t.Errorf("%+v accepted", o)
		}
	}
	if _, err := NewReader(context.Background(), "::bad", nil); err == nil {
		t.Error("bad URL accepted")
	}
}

func TestReaderSmallWhole(t *testing.T) {
	// A server without ranges still works for a file within one block.
	data := downloadData(800)
	s := &downloadServer{data: data, ignoreRange: true}
	r := readerOpen(t, downloadStart(t, s), 1000, 0)
	got, err := io.ReadAll(io.NewSectionReader(r, 0, r.Size()))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("%d bytes, %v", len(got), err)
	}
	if n := len(s.requestHeaders()); n != 1 {
		t.Errorf("%d requests", n)
	}
}

func TestReaderEmpty(t *testing.T) {
	s := &downloadServer{data: []byte{}, etag: `"e"`}
	r := readerOpen(t, downloadStart(t, s), 0, 0)
	if r.Size() != 0 {
		t.Fatalf("Size %d", r.Size())
	}
	if n, err := r.Read(make([]byte, 4)); n != 0 || err != io.EOF {
		t.Errorf("Read: %d, %v", n, err)
	}
}

func TestReaderRetry(t *testing.T) {
	data := downloadData(3000)
	s := &downloadServer{data: data, etag: `"v1"`, statuses: []int{http.StatusServiceUnavailable, 0, http.StatusBadGateway}}
	r := readerOpen(t, downloadStart(t, s), 1000, 0)
	p := make([]byte, 100)
	if _, err := r.ReadAt(p, 1500); err != nil || !bytes.Equal(p, data[1500:1600]) {
		t.Fatalf("ReadAt: %v", err)
	}
	if got := len(s.requestHeaders()); got != 4 {
		t.Errorf("%d requests, want 4", got)
	}
}

// readerCutWriter breaks the connection after left body bytes.
type readerCutWriter struct {
	http.ResponseWriter
	left int
}

func (w *readerCutWriter) Write(p []byte) (int, error) {
	if len(p) > w.left {
		w.ResponseWriter.Write(p[:w.left])
		w.ResponseWriter.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}
	w.left -= len(p)
	return w.ResponseWriter.Write(p)
}

func TestReaderShortBodyRetried(t *testing.T) {
	data := downloadData(3000)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		if n.Add(1) == 2 {
			w = &readerCutWriter{ResponseWriter: w, left: 300}
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	r := readerOpen(t, srv.URL, 1000, 0)
	p := make([]byte, 1000)
	if _, err := r.ReadAt(p, 1000); err != nil || !bytes.Equal(p, data[1000:2000]) {
		t.Fatalf("ReadAt: %v", err)
	}
	if got := n.Load(); got != 3 {
		t.Errorf("%d requests, want 3", got)
	}
}

func TestReaderCancelAndClose(t *testing.T) {
	data := downloadData(3000)
	var calls atomic.Int32
	gate := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		if r.Header.Get("Range") != "bytes=0-999" && calls.Add(1) == 1 {
			select { // hold the first block request
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	defer close(gate)
	waiting := make(chan struct{}, 1)
	testHookBlockWait = func() {
		select {
		case waiting <- struct{}{}:
		default:
		}
	}
	t.Cleanup(func() { testHookBlockWait = nil })
	r := readerOpen(t, srv.URL, 1000, 0)

	// A caller whose context ends gives up; another caller waiting on
	// the same block fetches it itself.
	ctx, cancel := context.WithCancel(context.Background())
	errA := make(chan error, 1)
	go func() {
		_, err := r.ReadAtContext(ctx, make([]byte, 10), 1000)
		errA <- err
	}()
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	resB := make(chan error, 1)
	go func() {
		p := make([]byte, 10)
		_, err := r.ReadAt(p, 1000)
		if err == nil && !bytes.Equal(p, data[1000:1010]) {
			err = errors.New("wrong bytes")
		}
		resB <- err
	}()
	<-waiting // B waits on the block A fetches
	cancel()
	if err := <-errA; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller: %v", err)
	}
	if err := <-resB; err != nil {
		t.Fatalf("waiting caller: %v", err)
	}

	// Close stops a request in progress and later reads.
	calls.Store(0)
	errC := make(chan error, 1)
	go func() {
		_, err := r.ReadAt(make([]byte, 10), 2500)
		errC <- err
	}()
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	r.Close()
	if err := <-errC; !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("read during Close: %v", err)
	}
	if _, err := r.ReadAt(make([]byte, 10), 0); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("read after Close: %v", err)
	}
	if _, err := r.ReadAt(make([]byte, 10), r.Size()); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("read at the end after Close: %v", err)
	}
	if _, err := r.Seek(0, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(make([]byte, 10)); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("Read at the end after Close: %v", err)
	}
}

// TestReaderIfRangeIgnored has a server that ignores If-Range and keeps
// answering 206 for a file whose ETag changed: the Reader still reports
// ErrChanged.
func TestReaderIfRangeIgnored(t *testing.T) {
	data := downloadData(3000)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		etag := `"v2"`
		if calls.Add(1) == 1 {
			etag = `"v1"`
		}
		var first, last int
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &first, &last); err != nil {
			http.Error(w, "no range", http.StatusBadRequest)
			return
		}
		last = min(last, len(data)-1)
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, len(data)))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(data[first : last+1])
	}))
	defer srv.Close()
	r := readerOpen(t, srv.URL, 1000, 0)
	if _, err := r.ReadAt(make([]byte, 10), 2000); !errors.Is(err, ErrChanged) {
		t.Fatalf("err %v, want ErrChanged", err)
	}
	if c := calls.Load(); c != 2 {
		t.Errorf("%d requests, want 2 (ErrChanged is not retried)", c)
	}
}
