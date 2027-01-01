package widget

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
)

// gatedSource is an Open that holds every load until the test lets it
// go, and records the order in which they started.
type gatedSource struct {
	data    []byte
	started chan string
	release chan struct{}

	mu    sync.Mutex
	order []string
}

func newGatedSource(t *testing.T) *gatedSource {
	return &gatedSource{data: asyncImagePNG(t, 8, 8), started: make(chan string, 64), release: make(chan struct{}, 64)}
}

func (g *gatedSource) open(ctx context.Context, src any) (io.ReadCloser, error) {
	s := src.(string)
	g.mu.Lock()
	g.order = append(g.order, s)
	g.mu.Unlock()
	g.started <- s
	select {
	case <-g.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return io.NopCloser(bytes.NewReader(g.data)), nil
}

// imageWaitFor spins until ok, which another goroutine makes true.
func imageWaitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); runtime.Gosched() {
		if time.Now().After(end) {
			t.Fatal("timed out waiting until " + what)
		}
	}
}

func imageQueued(c *ImageCache) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.queue.waiting)
}

func imageCallers(c *ImageCache, src string) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, a := range c.loading {
		if k.src == src {
			n += a.callers
		}
	}
	return n
}

// imageFreeSlots is how many slots are not taken.
func imageFreeSlots(c *ImageCache) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.queue.free
}

// The load asked for last starts next, and a source asked for again
// moves to the front.
func TestImageCacheNewestFirst(t *testing.T) {
	g := newGatedSource(t)
	c := NewImageCache(&ImageCacheOptions{Open: g.open, MaxLoads: 1})
	var wg sync.WaitGroup
	load := func(src string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Load(context.Background(), src, 0, 0); err != nil {
				t.Error(err)
			}
		}()
	}
	load("first")
	<-g.started
	for i, src := range []string{"a", "b", "c"} {
		load(src)
		imageWaitFor(t, src+" waits", func() bool { return imageQueued(c) == i+1 })
	}
	load("a") // asked again: now the newest
	imageWaitFor(t, "a is joined", func() bool { return imageCallers(c, "a") == 2 })
	for range 4 {
		g.release <- struct{}{}
	}
	wg.Wait()
	if want := []string{"first", "a", "c", "b"}; !slices.Equal(g.order, want) {
		t.Errorf("order %v, want %v", g.order, want)
	}
}

// LoadAsync takes its place in the order when it is called.
func TestImageCacheLoadAsyncOrder(t *testing.T) {
	g := newGatedSource(t)
	c := NewImageCache(&ImageCacheOptions{Open: g.open, MaxLoads: 1, MaxQueued: 1})
	done := make(chan bool, 8)
	for i, src := range []string{"first", "a", "b", "c"} {
		c.LoadAsync(context.Background(), src, func(img image.Image) { done <- img != nil })
		if i == 0 {
			<-g.started
		} else {
			imageWaitFor(t, src+" waits", func() bool { return imageQueued(c) == i })
		}
	}
	for range 4 {
		g.release <- struct{}{}
	}
	for range 4 {
		if !<-done {
			t.Error("a LoadAsync failed: it must not be dropped")
		}
	}
	if want := []string{"first", "c", "b", "a"}; !slices.Equal(g.order, want) {
		t.Errorf("order %v, want %v", g.order, want)
	}
}

// Past MaxQueued the load asked for longest ago is dropped.
func TestImageCacheMaxQueued(t *testing.T) {
	g := newGatedSource(t)
	c := NewImageCache(&ImageCacheOptions{Open: g.open, MaxLoads: 1, MaxQueued: 2})
	errs := map[string]chan error{}
	ask := func(src string, droppable bool) {
		ch := make(chan error, 1)
		errs[src] = ch
		seq := c.seq.Add(1)
		go func() {
			_, err := c.ask(context.Background(), src, 0, 0, seq, droppable)
			ch <- err
		}()
	}
	ask("first", true)
	<-g.started
	ask("kept", false) // the oldest waiting, but not droppable
	imageWaitFor(t, "kept waits", func() bool { return imageQueued(c) == 1 })
	for i, src := range []string{"a", "b"} {
		ask(src, true)
		imageWaitFor(t, src+" waits", func() bool { return imageQueued(c) == i+2 })
	}
	ask("c", true)
	if err := <-errs["a"]; !errors.Is(err, errImageDropped) {
		t.Fatalf("a: %v, want dropped", err)
	}
	for range 4 {
		g.release <- struct{}{}
	}
	for _, src := range []string{"first", "kept", "b", "c"} {
		if err := <-errs[src]; err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
	if n := imageFreeSlots(c); n != 1 {
		t.Errorf("%d slots free, want 1", n)
	}
}

// A load cancelled while it waits leaves the queue.
func TestImageCacheCancelQueued(t *testing.T) {
	g := newGatedSource(t)
	c := NewImageCache(&ImageCacheOptions{Open: g.open, MaxLoads: 1})
	done := make(chan error, 2)
	go func() { _, err := c.Load(context.Background(), "first", 0, 0); done <- err }()
	<-g.started
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _, err := c.Load(ctx, "a", 0, 0); done <- err }()
	imageWaitFor(t, "a waits", func() bool { return imageQueued(c) == 1 })
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	imageWaitFor(t, "a has left", func() bool { return imageQueued(c) == 0 })
	g.release <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	imageWaitFor(t, "the slot is free", func() bool { return imageFreeSlots(c) == 1 })
}

// An AsyncImage whose load was dropped shows no error and asks again.
func TestAsyncImageDroppedAsksAgain(t *testing.T) {
	g := newGatedSource(t)
	c := NewImageCache(&ImageCacheOptions{Open: g.open, MaxLoads: 1, MaxQueued: 1})
	a := NewAsyncImage("a")
	a.Cache = c
	a.OnLoad = func(err error) {
		if err != nil {
			t.Errorf("OnLoad(%v)", err)
		}
	}
	r, _ := newTestRoot(t, 100, 100, a)
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }

	other := make(chan error, 1)
	go func() { _, err := c.Load(context.Background(), "busy", 0, 0); other <- err }()
	<-g.started
	r.Frame()
	task := a.task
	imageWaitFor(t, "a waits", func() bool { return imageQueued(c) == 1 })
	newer := make(chan error, 1)
	go func() {
		_, err := c.ask(context.Background(), "newer", 0, 0, c.seq.Add(1), true)
		newer <- err
	}()
	<-task.Done() // dropped
	r.Frame()
	if a.Err() != nil || a.Loading() {
		t.Fatalf("after the drop: err %v, loading %v", a.Err(), a.Loading())
	}
	for range 3 {
		g.release <- struct{}{}
	}
	if err := <-other; err != nil {
		t.Fatal(err)
	}
	if err := <-newer; err != nil {
		t.Fatal(err)
	}
	now = now.Add(imageAskAgain)
	r.Frame()
	if !a.Loading() {
		t.Fatal("not asked again")
	}
	<-a.task.Done()
	r.Frame()
	if !a.Loaded() {
		t.Fatalf("not loaded: %v", a.Err())
	}
}
