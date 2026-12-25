package widget

import (
	"bytes"
	"context"
	"io"
	"sync"
	"testing"
	"time"
)

// changingSource is a picture that changes while it is being loaded: the
// first open reads the old one and then blocks.
type changingSource struct {
	mu      sync.Mutex
	data    []byte
	opens   int
	started chan struct{}
	release chan struct{}
}

func newChangingSource(t *testing.T) *changingSource {
	return &changingSource{data: asyncImagePNG(t, 64, 64), started: make(chan struct{}), release: make(chan struct{})}
}

func (z *changingSource) open(context.Context, any) (io.ReadCloser, error) {
	z.mu.Lock()
	z.opens++
	n, data := z.opens, z.data // what the file held when it was read
	z.mu.Unlock()
	if n == 1 {
		close(z.started)
		<-z.release
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (z *changingSource) change(t *testing.T) {
	z.mu.Lock()
	z.data = asyncImagePNG(t, 128, 128)
	z.mu.Unlock()
}

func TestImageCacheRemoveDuringLoad(t *testing.T) {
	for name, drop := range map[string]func(*ImageCache){
		"Remove": func(c *ImageCache) { c.Remove("a") },
		"Purge":  (*ImageCache).Purge,
	} {
		z := newChangingSource(t)
		c := NewImageCache(&ImageCacheOptions{Open: z.open})
		done := make(chan struct{})
		go func() { c.Load(context.Background(), "a", 0, 0); close(done) }()
		<-z.started
		z.change(t)
		drop(c)
		close(z.release)
		<-done
		if n := c.Len(); n != 0 {
			t.Errorf("%s: the old picture was kept (%d pictures)", name, n)
		}
		s, err := c.Load(context.Background(), "a", 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if s.W != 128 {
			t.Errorf("%s: Load gives the old %dx%d picture", name, s.W, s.H)
		}
		// The new one is kept.
		if _, err := c.Load(context.Background(), "a", 0, 0); err != nil || z.opens != 2 || c.Len() != 1 {
			t.Errorf("%s: opens %d, pictures %d, err %v", name, z.opens, c.Len(), err)
		}
	}
}

// Two AsyncImages show one file, which changes while it loads; Reload on
// one must not join the load the other waits for.
func TestAsyncImageReloadDuringSharedLoad(t *testing.T) {
	z := newChangingSource(t)
	c := NewImageCache(&ImageCacheOptions{Open: z.open})
	c.decoding = make(chan struct{}, 2) // also on a one-CPU machine
	a, b := NewAsyncImage("a"), NewAsyncImage("a")
	a.Cache, b.Cache = c, c
	r, h := newTestRoot(t, 200, 100, Row(Grow(a, 1), Grow(b, 1)))
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("timed out waiting until " + what)
			}
			r.Frame()
			r.Paint(h.Framebuffer())
		}
	}
	waiting := func() (n int) {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, k := range c.loading {
			n += k
		}
		return n
	}
	until("both wait on the load", func() bool { return waiting() == 2 })
	<-z.started
	z.change(t)
	a.Reload()
	until("the reloaded image is there", func() bool { return a.pic != nil })
	if a.pic.W != 128 {
		t.Errorf("reloaded image shows the old %dx%d picture", a.pic.W, a.pic.H)
	}
	close(z.release)
	until("the other load ends", func() bool { return !b.Loading() })
}
