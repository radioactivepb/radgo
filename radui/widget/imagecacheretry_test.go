package widget

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"
)

var (
	errImageTestBusy = errors.New("busy")
	errImageTestGone = errors.New("gone")
)

// flakySource fails each source as many times as fail says.
type flakySource struct {
	data []byte
	mu   sync.Mutex
	fail map[string]int
	with error
	n    map[string]int
}

func newFlakySource(t *testing.T, with error, fail map[string]int) *flakySource {
	return &flakySource{data: asyncImagePNG(t, 8, 8), with: with, fail: fail, n: map[string]int{}}
}

func (f *flakySource) open(_ context.Context, src any) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := src.(string)
	f.n[s]++
	if f.n[s] <= f.fail[s] {
		return nil, f.with
	}
	return io.NopCloser(bytes.NewReader(f.data)), nil
}

func (f *flakySource) count(s string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n[s]
}

func imageTemporary(err error) bool { return errors.Is(err, errImageTestBusy) }

// recordSleep makes c's waits end at once and returns them.
func recordSleep(c *ImageCache) *[]time.Duration {
	var mu sync.Mutex
	waits := &[]time.Duration{}
	c.sleep = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		*waits = append(*waits, d)
		mu.Unlock()
		return ctx.Err()
	}
	return waits
}

func TestImageCacheRetry(t *testing.T) {
	s := time.Second
	for _, tc := range []struct {
		name  string
		opt   ImageCacheOptions
		with  error
		fail  int
		opens int
		waits []time.Duration
		ok    bool
	}{
		{"recovers", ImageCacheOptions{Temporary: imageTemporary}, errImageTestBusy, 2, 3, []time.Duration{2 * s, 4 * s}, true},
		{"gives up", ImageCacheOptions{Temporary: imageTemporary}, errImageTestBusy, 9, 4, []time.Duration{2 * s, 4 * s, 8 * s}, false},
		{"permanent", ImageCacheOptions{Temporary: imageTemporary}, errImageTestGone, 9, 1, nil, false},
		{"no Temporary", ImageCacheOptions{}, errImageTestBusy, 9, 1, nil, false},
		{"none", ImageCacheOptions{Temporary: imageTemporary, Retries: -1}, errImageTestBusy, 9, 1, nil, false},
		{"capped", ImageCacheOptions{Temporary: imageTemporary, Retries: 3, RetryWait: 25 * s}, errImageTestBusy, 9, 4, []time.Duration{25 * s, 50 * s, 60 * s}, false},
		{"long wait", ImageCacheOptions{Temporary: imageTemporary, Retries: 2, RetryWait: 90 * s}, errImageTestBusy, 9, 3, []time.Duration{90 * s, 90 * s}, false},
	} {
		f := newFlakySource(t, tc.with, map[string]int{"a": tc.fail})
		tc.opt.Open = f.open
		c := NewImageCache(&tc.opt)
		waits := recordSleep(c)
		_, err := c.Load(context.Background(), "a", 0, 0)
		if (err == nil) != tc.ok || !tc.ok && !errors.Is(err, tc.with) {
			t.Errorf("%s: err %v", tc.name, err)
		}
		if f.count("a") != tc.opens || !slices.Equal(*waits, tc.waits) {
			t.Errorf("%s: %d opens, waits %v; want %d, %v", tc.name, f.count("a"), *waits, tc.opens, tc.waits)
		}
	}
}

// A failure while reading is classified too.
func TestImageCacheRetryRead(t *testing.T) {
	data := asyncImagePNG(t, 8, 8)
	var n int
	c := NewImageCache(&ImageCacheOptions{
		Temporary: func(err error) bool { return errors.Is(err, io.ErrUnexpectedEOF) },
		Open: func(context.Context, any) (io.ReadCloser, error) {
			if n++; n == 1 {
				return io.NopCloser(io.MultiReader(bytes.NewReader(data[:10]), errImageReader{})), nil
			}
			return io.NopCloser(bytes.NewReader(data)), nil
		},
	})
	recordSleep(c)
	if _, err := c.Load(context.Background(), "a", 0, 0); err != nil || n != 2 {
		t.Fatalf("%v after %d opens", err, n)
	}
}

type errImageReader struct{}

func (errImageReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// A load holds no slot while it waits to try again, and stops waiting
// when nobody wants it.
func TestImageCacheRetryWaitFreesSlot(t *testing.T) {
	f := newFlakySource(t, errImageTestBusy, map[string]int{"a": 9})
	c := NewImageCache(&ImageCacheOptions{Open: f.open, MaxLoads: 1, Temporary: imageTemporary, FailedRest: time.Hour})
	waiting, ended := make(chan struct{}), make(chan struct{})
	c.sleep = func(ctx context.Context, _ time.Duration) error {
		close(waiting)
		<-ctx.Done()
		close(ended)
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := c.Load(ctx, "a", 0, 0); done <- err }()
	<-waiting
	if _, err := c.Load(context.Background(), "b", 0, 0); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	<-ended
	if _, ok := c.resting("a"); ok {
		t.Error("a cancelled load rests")
	}
}

func TestImageCacheFailedRest(t *testing.T) {
	f := newFlakySource(t, errImageTestGone, map[string]int{"a": 3})
	c := NewImageCache(&ImageCacheOptions{Open: f.open, FailedRest: time.Minute})
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	load := func(opens int, ok bool) {
		t.Helper()
		_, err := c.Load(context.Background(), "a", 0, 0)
		if (err == nil) != ok || !ok && !errors.Is(err, errImageTestGone) {
			t.Fatalf("err %v", err)
		}
		if f.count("a") != opens {
			t.Fatalf("%d opens, want %d", f.count("a"), opens)
		}
	}
	load(1, false)
	now = now.Add(time.Minute - 1)
	load(1, false) // resting
	now = now.Add(1)
	load(2, false)
	c.Remove("a")
	load(3, false)
	c.Purge()
	load(4, true)
}

// A source removed while its load runs does not rest.
func TestImageCacheRemoveDuringFailure(t *testing.T) {
	g := make(chan struct{})
	started := make(chan struct{})
	c := NewImageCache(&ImageCacheOptions{FailedRest: time.Hour, Open: func(context.Context, any) (io.ReadCloser, error) {
		close(started)
		<-g
		return nil, errImageTestGone
	}})
	done := make(chan struct{})
	go func() { c.Load(context.Background(), "a", 0, 0); close(done) }()
	<-started
	c.Remove("a")
	close(g)
	<-done
	if _, ok := c.resting("a"); ok {
		t.Error("the old failure rests")
	}
}

// A failed AsyncImage asks again once the cache's rest has passed.
func TestAsyncImageFailedRest(t *testing.T) {
	f := newFlakySource(t, errImageTestGone, map[string]int{"a": 1})
	c := NewImageCache(&ImageCacheOptions{Open: f.open, FailedRest: time.Minute})
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	a := NewAsyncImage("a")
	a.Cache = c
	r, h := newTestRoot(t, 100, 100, a)
	r.clock = c.now
	r.Frame()
	<-a.task.Done()
	r.Frame()
	if !errors.Is(a.Err(), errImageTestGone) {
		t.Fatal(a.Err())
	}
	r.Paint(h.Framebuffer())
	r.Frame()
	if d := r.Deadline(); d != time.Minute {
		t.Fatalf("Deadline %v, want the end of the rest", d)
	}
	now = now.Add(time.Second)
	r.Invalidate()
	r.Frame()
	if a.Loading() {
		t.Fatal("asked again during the rest")
	}
	now = now.Add(time.Minute)
	r.Frame()
	if !a.Loading() {
		t.Fatal("not asked again")
	}
	<-a.task.Done()
	r.Frame()
	if !a.Loaded() || a.Err() != nil {
		t.Fatal(a.Err())
	}
}

// A rest that ended before the UI goroutine heard of the failure, as in a
// minimized window, does not leave the AsyncImage failed for good.
func TestAsyncImageFailedRestOver(t *testing.T) {
	f := newFlakySource(t, errImageTestGone, map[string]int{"a": 1})
	c := NewImageCache(&ImageCacheOptions{Open: f.open, FailedRest: time.Minute})
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	a := NewAsyncImage("a")
	a.Cache = c
	r, _ := newTestRoot(t, 100, 100, a)
	r.clock = c.now
	r.Frame()
	<-a.task.Done()
	now = now.Add(time.Hour)
	for range 3 {
		r.Frame()
		if a.task != nil {
			<-a.task.Done()
		}
	}
	r.Frame()
	if !a.Loaded() {
		t.Fatalf("not loaded: %v after %d tries", a.Err(), f.count("a"))
	}
}

// A source that cannot be a map key fails without a panic, for good.
func TestAsyncImageFailedRestBadSource(t *testing.T) {
	c := NewImageCache(&ImageCacheOptions{FailedRest: time.Minute})
	a := NewAsyncImage([]string{"a"})
	a.Cache = c
	r, _ := newTestRoot(t, 100, 100, a)
	r.Frame()
	<-a.task.Done()
	r.Frame()
	if !errors.Is(a.Err(), ErrImageSource) || !a.retryAt.IsZero() {
		t.Fatalf("%v, again at %v", a.Err(), a.retryAt)
	}
}
