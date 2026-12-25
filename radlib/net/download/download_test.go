package download

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/retry"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/sys/flock"
	"git.radon.win/radon/radgo/radlib/web/sri"
)

// downloadServer serves one file with net/http's own Range and If-Range
// handling, and can misbehave in the ways a real server or network does.
type downloadServer struct {
	mu           sync.Mutex
	data         []byte
	etag         string // "" for none
	lastModified time.Time
	disposition  string
	ignoreRange  bool
	chunked      bool   // no Content-Length
	dropAfter    []int  // per request: cut the connection after this many body bytes (-1: don't)
	statuses     []int  // per request: answer with this status first (0: serve)
	retryAfter   string // sent with the statuses above
	requests     []http.Header
	paths        []string
}

func (s *downloadServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	n := len(s.requests)
	s.requests = append(s.requests, r.Header.Clone())
	s.paths = append(s.paths, r.URL.Path)
	data, etag, lm := s.data, s.etag, s.lastModified
	status := 0
	if n < len(s.statuses) {
		status = s.statuses[n]
	}
	drop := -1
	if n < len(s.dropAfter) {
		drop = s.dropAfter[n]
	}
	s.mu.Unlock()

	if status != 0 {
		if s.retryAfter != "" {
			w.Header().Set("Retry-After", s.retryAfter)
		}
		w.WriteHeader(status)
		return
	}
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	if s.disposition != "" {
		w.Header().Set("Content-Disposition", s.disposition)
	}
	if s.ignoreRange {
		r.Header.Del("Range")
	}
	if s.chunked || drop >= 0 {
		// Write the body by hand so it can be cut short.
		start := 0
		if rng := r.Header.Get("Range"); rng != "" && !s.ignoreRange {
			fmt.Sscanf(rng, "bytes=%d-", &start)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
			if !s.chunked {
				w.Header().Set("Content-Length", strconv.Itoa(len(data)-start))
			}
			w.WriteHeader(http.StatusPartialContent)
		} else {
			if !lm.IsZero() {
				w.Header().Set("Last-Modified", lm.UTC().Format(http.TimeFormat))
			}
			if !s.chunked {
				w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			}
		}
		body := data[start:]
		if drop >= 0 && drop < len(body) {
			w.Write(body[:drop])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		w.Write(body)
		return
	}
	http.ServeContent(w, r, "", lm, bytes.NewReader(data))
}

func (s *downloadServer) requestHeaders() []http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

func downloadStart(t *testing.T, s *downloadServer) string {
	t.Helper()
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return ts.URL + "/files/data.bin"
}

func downloadData(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/251)
	}
	return b
}

// downloadFastRetry retries without real waiting.
var downloadFastRetry = &retry.Options{Initial: time.Microsecond, Max: time.Microsecond}

func downloadWant(t *testing.T, name string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s: %d bytes, want %d (equal length: %v)", name, len(got), len(want), len(got) == len(want))
	}
}

func downloadEntries(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

func downloadOnly(t *testing.T, dir string, names ...string) {
	t.Helper()
	if got := downloadEntries(t, dir); !slices.Equal(got, names) {
		t.Fatalf("folder holds %q, want %q", got, names)
	}
}

func TestDownloadFile(t *testing.T) {
	data := downloadData(100_000)
	srv := &downloadServer{data: data, etag: `"v1"`}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	name := filepath.Join(dir, "out.bin")
	var last Progress
	calls := 0
	res, err := File(context.Background(), u, name, &Options{
		Header:     http.Header{"User-Agent": {"radlib-test"}, "Range": {"bytes=5-"}},
		OnProgress: func(p Progress) { last = p; calls++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
	downloadOnly(t, dir, "out.bin")
	if res.Name != name || res.Size != int64(len(data)) || res.Resumed != 0 {
		t.Errorf("Result %+v", res)
	}
	if calls == 0 || last.Done != int64(len(data)) || last.Total != int64(len(data)) || last.ETA != 0 {
		t.Errorf("last progress %+v after %d calls", last, calls)
	}
	h := srv.requestHeaders()
	if len(h) != 1 || h[0].Get("User-Agent") != "radlib-test" || h[0].Get("Range") != "" || h[0].Get("Accept-Encoding") != "identity" {
		t.Errorf("requests %v", h)
	}
}

func TestDownloadResumeAfterDrop(t *testing.T) {
	data := downloadData(50_000)
	sum := sha256.Sum256(data)
	for _, tc := range []struct {
		name string
		etag string
		lm   time.Time
		want string // If-Range of the second request
	}{
		{"etag", `"abc"`, time.Time{}, `"abc"`},
		{"last-modified", "", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), "Fri, 02 Jan 2026 03:04:05 GMT"},
		{"weak etag uses date", `W/"abc"`, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), "Fri, 02 Jan 2026 03:04:05 GMT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := &downloadServer{data: data, etag: tc.etag, lastModified: tc.lm, dropAfter: []int{12_345}}
			u := downloadStart(t, srv)
			dir := t.TempDir()
			name := filepath.Join(dir, "out.bin")
			res, err := File(context.Background(), u, name, &Options{
				Retry:     downloadFastRetry,
				Integrity: sri.Sum(sri.SHA256, data),
				Hash:      sha256.New,
				Sum:       sum[:],
			})
			if err != nil {
				t.Fatal(err)
			}
			downloadWant(t, name, data)
			downloadOnly(t, dir, "out.bin")
			h := srv.requestHeaders()
			if len(h) != 2 || h[1].Get("Range") != "bytes=12345-" || h[1].Get("If-Range") != tc.want {
				t.Fatalf("second request Range %q If-Range %q (of %d)", h[len(h)-1].Get("Range"), h[len(h)-1].Get("If-Range"), len(h))
			}
			if res.Resumed != 0 {
				t.Errorf("Resumed %d, want 0 (resumed within the call)", res.Resumed)
			}
		})
	}
}

func TestDownloadResumeNextCall(t *testing.T) {
	data := downloadData(40_000)
	srv := &downloadServer{data: data, etag: `"v1"`, dropAfter: []int{30_000}}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	name := filepath.Join(dir, "out.bin")
	_, err := File(context.Background(), u, name, &Options{Retry: &retry.Options{MaxAttempts: 1}})
	if !errors.Is(err, retry.ErrExhausted) {
		t.Fatalf("first call: %v, want ErrExhausted", err)
	}
	downloadOnly(t, dir, "out.bin.part", "out.bin.part.meta")
	var first Progress
	res, err := File(context.Background(), u, name, &Options{
		Integrity:  sri.Sum(sri.SHA512, data), // hashed from the .part file too
		OnProgress: func(p Progress) { first = p },
	})
	if err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
	downloadOnly(t, dir, "out.bin")
	if res.Resumed != 30_000 || first.Resumed != 30_000 {
		t.Errorf("Resumed %d, progress %+v; want 30000", res.Resumed, first)
	}
}

func TestDownloadRemoteChanged(t *testing.T) {
	old := downloadData(20_000)
	srv := &downloadServer{data: old, etag: `"v1"`, dropAfter: []int{10_000}}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	name := filepath.Join(dir, "out.bin")
	if _, err := File(context.Background(), u, name, &Options{Retry: &retry.Options{MaxAttempts: 1}}); err == nil {
		t.Fatal("first call succeeded")
	}
	data := bytes.Repeat([]byte("new"), 9000)
	srv.mu.Lock()
	srv.data, srv.etag = data, `"v2"`
	srv.mu.Unlock()
	if _, err := File(context.Background(), u, name, nil); err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
	h := srv.requestHeaders()
	if h[1].Get("If-Range") != `"v1"` {
		t.Errorf("If-Range %q", h[1].Get("If-Range"))
	}
}

func TestDownloadNoValidatorRestarts(t *testing.T) {
	data := downloadData(20_000)
	srv := &downloadServer{data: data, dropAfter: []int{5_000}}
	u := downloadStart(t, srv)
	name := filepath.Join(t.TempDir(), "out.bin")
	if _, err := File(context.Background(), u, name, &Options{Retry: downloadFastRetry}); err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
	for i, h := range srv.requestHeaders() {
		if h.Get("Range") != "" {
			t.Errorf("request %d asked for %q without a validator", i, h.Get("Range"))
		}
	}
}

func TestDownloadServerIgnoresRange(t *testing.T) {
	data := downloadData(20_000)
	srv := &downloadServer{data: data, etag: `"x"`, ignoreRange: true, dropAfter: []int{5_000}}
	u := downloadStart(t, srv)
	name := filepath.Join(t.TempDir(), "out.bin")
	if _, err := File(context.Background(), u, name, &Options{Retry: downloadFastRetry}); err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
}

func TestDownloadAlreadyComplete(t *testing.T) {
	data := downloadData(3_000)
	srv := &downloadServer{data: data, etag: `"x"`}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	name := filepath.Join(dir, "out.bin")
	// A .part file that holds everything, as after a crash before the
	// rename: the server answers 416 and the file is published.
	os.WriteFile(name+PartSuffix, data, 0o644)
	os.WriteFile(name+MetaSuffix, validator{etag: `"x"`, length: int64(len(data)), source: sourceOf(u)}.marshal(), 0o644)
	res, err := File(context.Background(), u, name, &Options{Integrity: sri.Sum(sri.SHA256, data)})
	if err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
	downloadOnly(t, dir, "out.bin")
	if res.Resumed != int64(len(data)) {
		t.Errorf("Resumed %d", res.Resumed)
	}
}

func TestDownloadPartLargerThanFile(t *testing.T) {
	data := downloadData(3_000)
	srv := &downloadServer{data: data, etag: `"x"`}
	u := downloadStart(t, srv)
	name := filepath.Join(t.TempDir(), "out.bin")
	os.WriteFile(name+PartSuffix, downloadData(5_000), 0o644)
	os.WriteFile(name+MetaSuffix, validator{etag: `"x"`, length: -1, source: sourceOf(u)}.marshal(), 0o644)
	if _, err := File(context.Background(), u, name, &Options{Retry: downloadFastRetry}); err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
}

// downloadClock is a retry.Clock that records sleeps without sleeping.
type downloadClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func (c *downloadClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *downloadClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return ctx.Err()
}

func TestDownloadRetryAfter(t *testing.T) {
	data := downloadData(1_000)
	srv := &downloadServer{data: data, statuses: []int{503, 429}, retryAfter: "7"}
	u := downloadStart(t, srv)
	name := filepath.Join(t.TempDir(), "out.bin")
	clock := &downloadClock{now: time.Now()}
	if _, err := File(context.Background(), u, name, &Options{Retry: &retry.Options{Clock: clock}}); err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
	if !slices.Equal(clock.sleeps, []time.Duration{7 * time.Second, 7 * time.Second}) {
		t.Errorf("slept %v, want the server's 7s twice", clock.sleeps)
	}
}

func TestDownloadStatusError(t *testing.T) {
	srv := &downloadServer{statuses: []int{404}}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	_, err := File(context.Background(), u, filepath.Join(dir, "out.bin"), &Options{Retry: downloadFastRetry})
	var se *StatusError
	if !errors.As(err, &se) || se.StatusCode != 404 {
		t.Fatalf("err %v, want a 404 StatusError", err)
	}
	if len(srv.requestHeaders()) != 1 {
		t.Errorf("%d requests, want 1", len(srv.requestHeaders()))
	}
	downloadOnly(t, dir)
}

func TestDownloadExhausted(t *testing.T) {
	srv := &downloadServer{statuses: []int{500, 500, 500}}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	_, err := File(context.Background(), u, filepath.Join(dir, "out.bin"), &Options{Retry: &retry.Options{MaxAttempts: 3, Initial: time.Microsecond}})
	var se *retry.StatusError
	if !errors.Is(err, retry.ErrExhausted) || !errors.As(err, &se) || se.StatusCode != 500 {
		t.Fatalf("err %v", err)
	}
	downloadOnly(t, dir)
}

// A misspelled hash must not turn the check off.
func TestDownloadIntegrityUnknown(t *testing.T) {
	u := downloadStart(t, &downloadServer{data: downloadData(100)})
	dir := t.TempDir()
	for _, s := range []string{"sha-256-x", "sha256:00", "blake3-abc"} {
		if _, err := File(context.Background(), u, filepath.Join(dir, "out.bin"), &Options{Integrity: s}); err == nil {
			t.Errorf("Integrity %q: no error", s)
		}
	}
	downloadOnly(t, dir)
}

func TestDownloadMismatch(t *testing.T) {
	data := downloadData(10_000)
	srv := &downloadServer{data: data, etag: `"x"`}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	name := filepath.Join(dir, "out.bin")
	os.WriteFile(name, []byte("old"), 0o644)

	_, err := File(context.Background(), u, name, &Options{Integrity: sri.Sum(sri.SHA256, []byte("other"))})
	if !errors.Is(err, ErrMismatch) || !errors.Is(err, sri.ErrMismatch) {
		t.Errorf("SRI: %v", err)
	}
	downloadOnly(t, dir, "out.bin")
	downloadWant(t, name, []byte("old"))

	_, err = File(context.Background(), u, name, &Options{Hash: sha256.New, Sum: make([]byte, 32)})
	if !errors.Is(err, ErrMismatch) {
		t.Errorf("Sum: %v", err)
	}
	downloadOnly(t, dir, "out.bin")

	if _, err := File(context.Background(), u, name, &Options{Hash: sha256.New}); err == nil {
		t.Error("Hash without Sum accepted")
	}
}

func TestDownloadTooLarge(t *testing.T) {
	data := downloadData(10_000)
	for _, chunked := range []bool{false, true} {
		srv := &downloadServer{data: data, chunked: chunked, etag: `"x"`}
		u := downloadStart(t, srv)
		dir := t.TempDir()
		_, err := File(context.Background(), u, filepath.Join(dir, "out.bin"), &Options{MaxSize: 9_999})
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("chunked %v: %v, want ErrTooLarge", chunked, err)
		}
		downloadOnly(t, dir)
		if _, err := File(context.Background(), u, filepath.Join(dir, "out.bin"), &Options{MaxSize: 10_000}); err != nil {
			t.Errorf("chunked %v, exact limit: %v", chunked, err)
		}
	}
}

func TestDownloadBusy(t *testing.T) {
	srv := &downloadServer{data: downloadData(100)}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	name := filepath.Join(dir, "out.bin")
	f, err := os.OpenFile(name+PartSuffix, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := flock.Lock(f, flock.Exclusive); err != nil {
		t.Skip("no file locks here:", err)
	}
	if _, err := File(context.Background(), u, name, nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("err %v, want ErrBusy", err)
	}
	if len(srv.requestHeaders()) != 0 {
		t.Error("requested while busy")
	}
}

func TestDownloadCancel(t *testing.T) {
	data := downloadData(200_000)
	srv := &downloadServer{data: data, etag: `"x"`}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	name := filepath.Join(dir, "out.bin")
	ctx, cancel := context.WithCancel(context.Background())
	_, err := File(ctx, u, name, &Options{
		Limiter: retry.NewLimiter(1e12, 1000, nil), // small reads
		OnProgress: func(p Progress) {
			if p.Done >= 50_000 {
				cancel()
			}
		},
		ProgressInterval: time.Nanosecond,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want Canceled", err)
	}
	downloadOnly(t, dir, "out.bin.part", "out.bin.part.meta")
	if _, err := File(context.Background(), u, name, nil); err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
}

func TestDownloadLimiter(t *testing.T) {
	data := downloadData(64 << 10)
	srv := &downloadServer{data: data}
	u := downloadStart(t, srv)
	clock := &downloadClock{now: time.Now()}
	lim := retry.NewLimiter(16<<10, 4<<10, &retry.LimiterOptions{Clock: clock})
	name := filepath.Join(t.TempDir(), "out.bin")
	if _, err := File(context.Background(), u, name, &Options{Limiter: lim}); err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
	var slept time.Duration
	for _, d := range clock.sleeps {
		slept += d
	}
	// 64 KiB at 16 KiB/s with a 4 KiB burst: about 3.75 s of waiting.
	if slept < 3500*time.Millisecond || slept > 4*time.Second {
		t.Errorf("limiter waited %v, want about 3.75s", slept)
	}
}

func TestDownloadProgressRate(t *testing.T) {
	now := time.Unix(1000, 0)
	var got []Progress
	j, err := newJob("http://example.invalid/", &Options{
		now:        func() time.Time { return now },
		OnProgress: func(p Progress) { got = append(got, p) },
	})
	if err != nil {
		t.Fatal(err)
	}
	j.total, j.lastTick = 10_000, now
	for i := 1; i <= 4; i++ {
		now = now.Add(100 * time.Millisecond)
		j.off += 100 // 1000 B/s
		j.progress(false)
	}
	if len(got) != 1 {
		t.Fatalf("%d calls, want 1 (interval 250ms)", len(got))
	}
	p := got[0]
	if p.Done != 300 || p.Rate != 1000 || p.ETA != 9700*time.Millisecond {
		t.Errorf("progress %+v", p)
	}
	now = now.Add(time.Second)
	j.off += 3100 // 3200 bytes in 1.1 s since the last call
	j.progress(false)
	if want := 0.3*3200/1.1 + 0.7*1000; got[1].Rate < want-0.01 || got[1].Rate > want+0.01 {
		t.Errorf("smoothed rate %v, want %v", got[1].Rate, want)
	}
}

func TestDownloadToDir(t *testing.T) {
	data := downloadData(5_000)
	srv := &downloadServer{data: data, etag: `"x"`,
		disposition: `attachment; filename="fallback.bin"; filename*=UTF-8''%E2%82%AC%20rates.tar.gz`}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	for _, want := range []string{"€ rates.tar.gz", "€ rates (1).tar.gz"} {
		res, err := ToDir(context.Background(), u, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		if res.Name != filepath.Join(dir, want) {
			t.Errorf("Name %q, want %q", res.Name, want)
		}
		downloadWant(t, res.Name, data)
	}

	srv.disposition = `attachment; filename="../../etc/passwd"`
	res, err := ToDir(context.Background(), u, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(res.Name) != dir || filepath.Base(res.Name) != "_.._etc_passwd" {
		t.Errorf("Name %q", res.Name)
	}

	srv.disposition = ""
	res, err = ToDir(context.Background(), u, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.Name) != "data.bin" {
		t.Errorf("Name from the URL %q, want data.bin", res.Name)
	}
}

func TestDownloadToDirResume(t *testing.T) {
	data := downloadData(30_000)
	srv := &downloadServer{data: data, etag: `"x"`, disposition: "attachment; filename=f.zip", dropAfter: []int{10_000}}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	if _, err := ToDir(context.Background(), u, dir, &Options{Retry: &retry.Options{MaxAttempts: 1}}); err == nil {
		t.Fatal("first call succeeded")
	}
	downloadOnly(t, dir, "f.zip.part", "f.zip.part.meta")
	res, err := ToDir(context.Background(), u, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	downloadWant(t, filepath.Join(dir, "f.zip"), data)
	if res.Resumed != 10_000 {
		t.Errorf("Resumed %d", res.Resumed)
	}
	h := srv.requestHeaders()
	if len(h) != 3 || h[1].Get("Range") != "" || h[2].Get("Range") != "bytes=10000-" {
		t.Errorf("%d requests; second Range %q", len(h), h[len(h)-1].Get("Range"))
	}
}

func TestDownloadBadTargets(t *testing.T) {
	dir := t.TempDir()
	if _, err := File(context.Background(), "http://127.0.0.1:1/", dir, nil); err == nil {
		t.Error("File into a folder accepted")
	}
	if _, err := ToDir(context.Background(), "http://127.0.0.1:1/", filepath.Join(dir, "missing"), nil); err == nil {
		t.Error("ToDir into a missing folder accepted")
	}
	if _, err := File(context.Background(), "::bad", filepath.Join(dir, "x"), nil); err == nil {
		t.Error("bad URL accepted")
	}
	downloadOnly(t, dir)
}

func TestDownloadParseContentRange(t *testing.T) {
	for _, tc := range []struct {
		in                string
		first, last, size int64
		ok                bool
	}{
		{"bytes 0-99/100", 0, 99, 100, true},
		{"bytes 5-9/*", 5, 9, -1, true},
		{"bytes */100", -1, -1, 100, true},
		{"bytes */*", 0, 0, 0, false},
		{"bytes 5-4/100", 0, 0, 0, false},
		{"bytes 0-100/100", 0, 0, 0, false},
		{"bytes -1-5/10", 0, 0, 0, false},
		{"bytes 0-5", 0, 0, 0, false},
		{"items 0-5/10", 0, 0, 0, false},
		{"bytes 0-99999999999999999999/100", 0, 0, 0, false},
	} {
		f, l, s, ok := parseContentRange(tc.in)
		if ok != tc.ok || (ok && (f != tc.first || l != tc.last || s != tc.size)) {
			t.Errorf("%q: %d %d %d %v", tc.in, f, l, s, ok)
		}
	}
}

func TestDownloadMeta(t *testing.T) {
	for _, v := range []validator{
		{etag: `"a-b"`, length: 5, source: sourceOf("https://example.org/f")},
		{lastModified: "Fri, 02 Jan 2026 03:04:05 GMT", length: -1, source: sourceOf("https://example.org/f")},
		{etag: `"x"`, lastModified: "Fri, 02 Jan 2026 03:04:05 GMT", length: 0, source: sourceOf("https://example.org/f")},
		{lastModified: "Fri, 02 Jan 2026 03:04:05 GMT", length: 1, source: sourceOf("https://example.org/f"), query: queryOf("https://example.org/f?a")},
	} {
		got, ok := parseMeta(v.marshal())
		if !ok || got != v {
			t.Errorf("round trip of %+v: %+v %v", v, got, ok)
		}
	}
	source := "source " + sourceOf("https://example.org/f") + "\n"
	if _, ok := parseMeta([]byte("radlib-download 1\netag \"x\"\n" + source + "length 5\n")); !ok {
		t.Error("parseMeta refused a good file")
	}
	for _, bad := range []string{
		"radlib-download 1\netag \"x\"\nlength 5\n", // no source
		"radlib-download 1\netag \"x\"\nsource 12\nlength 5\n",
		"radlib-download 1\netag \"x\"\n" + source + "query 12\nlength 5\n",
		"", "radlib-download 1\n", "radlib-download 1\n" + source + "length 5\n",
		"radlib-download 1\netag W/\"x\"\n" + source + "length 5\n",
		"radlib-download 1\netag \"x\"\n" + source + "length -2\n",
		"radlib-download 1\netag \"x\"\n" + source + "length 5",
		"radlib-download 2\netag \"x\"\n" + source + "length 5\n",
		"radlib-download 1\netag \"x\"\n" + source + "length 5\nextra 1\n",
	} {
		if _, ok := parseMeta([]byte(bad)); ok {
			t.Errorf("parseMeta(%q) accepted", bad)
		}
	}
}

func TestDownloadWrongRange(t *testing.T) {
	data := downloadData(10_000)
	var n int
	var mu sync.Mutex
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		mu.Unlock()
		w.Header().Set("ETag", `"x"`)
		if r.Header.Get("Range") != "" {
			// Answers a range, but not the one asked for.
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-99/%d", len(data)))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(data[:100])
			return
		}
		w.Write(data)
	}))
	defer ts.Close()
	name := filepath.Join(t.TempDir(), "out.bin")
	os.WriteFile(name+PartSuffix, data[:500], 0o644)
	os.WriteFile(name+MetaSuffix, validator{etag: `"x"`, length: int64(len(data)), source: sourceOf(ts.URL)}.marshal(), 0o644)
	if _, err := File(context.Background(), ts.URL, name, &Options{Retry: downloadFastRetry}); err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
	if n != 2 {
		t.Errorf("%d requests, want 2", n)
	}
}

func TestDownloadRangeRefused(t *testing.T) {
	data := downloadData(1_000)
	srv := &downloadServer{data: data, etag: `"x"`}
	u := downloadStart(t, srv)
	name := filepath.Join(t.TempDir(), "out.bin")
	// The stored length is wrong, so the part looks too short; the server
	// says 416 with a smaller size and the download starts over.
	os.WriteFile(name+PartSuffix, downloadData(2_000), 0o644)
	os.WriteFile(name+MetaSuffix, validator{etag: `"x"`, length: -1, source: sourceOf(u)}.marshal(), 0o644)
	if _, err := File(context.Background(), u, name, &Options{Retry: downloadFastRetry}); err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
}

func TestDownloadToDirChangedAndStatus(t *testing.T) {
	data := downloadData(8_000)
	srv := &downloadServer{data: data, etag: `"new"`, disposition: "attachment; filename=f.bin"}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "f.bin"+PartSuffix), downloadData(3_000), 0o644)
	os.WriteFile(filepath.Join(dir, "f.bin"+MetaSuffix), validator{etag: `"old"`, length: 8_000, source: sourceOf(u)}.marshal(), 0o644)
	res, err := ToDir(context.Background(), u, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The ".part" file holds another file's data, which its own download
	// may still resume: ToDir leaves it alone and takes the next name.
	downloadWant(t, res.Name, data)
	if filepath.Base(res.Name) != "f (1).bin" {
		t.Errorf("Name %q, want f (1).bin", res.Name)
	}
	if res.Resumed != 0 || len(srv.requestHeaders()) != 1 {
		t.Errorf("Resumed %d after %d requests; want a fresh download in one", res.Resumed, len(srv.requestHeaders()))
	}

	srv.mu.Lock()
	srv.statuses = []int{0, 410}
	srv.mu.Unlock()
	var se *StatusError
	if _, err := ToDir(context.Background(), u, dir, nil); !errors.As(err, &se) || se.StatusCode != 410 {
		t.Errorf("err %v, want 410", err)
	}
	downloadOnly(t, dir, "f (1).bin", "f.bin"+PartSuffix, "f.bin"+MetaSuffix)
}

// downloadSymlink makes a symbolic link or skips the test where the
// system does not allow one.
func downloadSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symbolic links: %v", err)
	}
}

func TestDownloadPartSymlinkRefused(t *testing.T) {
	srv := &downloadServer{statuses: []int{404}}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("keep me"), 0o644)
	name := filepath.Join(dir, "out.bin")
	downloadSymlink(t, victim, name+PartSuffix)
	_, err := File(context.Background(), u, name, &Options{Retry: downloadFastRetry})
	if !errors.Is(err, atomicfile.ErrNotRegular) {
		t.Errorf("err %v, want ErrNotRegular", err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep me" {
		t.Errorf("victim holds %q", b)
	}
	if len(srv.requestHeaders()) != 0 {
		t.Errorf("%d requests, want none", len(srv.requestHeaders()))
	}
}

func TestDownloadMetaSymlink(t *testing.T) {
	data := downloadData(1_000)
	srv := &downloadServer{data: data, etag: `"x"`}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	name := filepath.Join(dir, "out.bin")
	// A valid validator behind a link is not trusted for a resume, and
	// the new validator is not written through the link.
	victim := filepath.Join(dir, "victim")
	meta := validator{etag: `"x"`, length: int64(len(data)), source: sourceOf(u)}.marshal()
	os.WriteFile(victim, meta, 0o644)
	os.WriteFile(name+PartSuffix, []byte("junk"), 0o644)
	downloadSymlink(t, victim, name+MetaSuffix)
	res, err := File(context.Background(), u, name, &Options{Retry: downloadFastRetry})
	if err != nil {
		t.Fatal(err)
	}
	downloadWant(t, name, data)
	if res.Resumed != 0 {
		t.Errorf("Resumed %d, want 0", res.Resumed)
	}
	if b, _ := os.ReadFile(victim); !bytes.Equal(b, meta) {
		t.Errorf("victim holds %q", b)
	}
	downloadOnly(t, dir, "out.bin", "victim")
}

func TestDownloadToDirLongName(t *testing.T) {
	data := downloadData(1_000)
	long := strings.Repeat("a", 250) + ".bin" // 254 bytes
	srv := &downloadServer{data: data, etag: `"x"`, disposition: "attachment; filename=" + long}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	res, err := ToDir(context.Background(), u, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	downloadWant(t, res.Name, data)
	base := filepath.Base(res.Name)
	if len(base)+len(MetaSuffix) > 255 || !strings.HasSuffix(base, ".bin") {
		t.Errorf("name %q (%d bytes) leaves no room for %s", base, len(base), MetaSuffix)
	}
	for i := range 3 {
		if n := numberedMax(long, i, maxToDirBytes); len(n) > maxToDirBytes {
			t.Errorf("numbered %d: %d bytes", i, len(n))
		}
	}
}

func TestDownloadToDirSkipsLockedPart(t *testing.T) {
	data := downloadData(1_000)
	srv := &downloadServer{data: data, etag: `"x"`, disposition: "attachment; filename=f.bin"}
	u := downloadStart(t, srv)
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "f.bin"+PartSuffix))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := flock.TryLock(f, flock.Exclusive); err != nil {
		t.Skipf("no locks: %v", err)
	}
	res, err := ToDir(context.Background(), u, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.Name) != "f (1).bin" {
		t.Errorf("Name %q, want f (1).bin", res.Name)
	}
	downloadWant(t, res.Name, data)
}
