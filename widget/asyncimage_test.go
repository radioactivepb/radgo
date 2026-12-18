package widget

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/image/meta"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// asyncImagePNG encodes a w×h picture, red in its left half and blue
// in its right.
func asyncImagePNG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{255, 0, 0, 255}
			if x >= w/2 {
				c = color.NRGBA{0, 0, 255, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// asyncImageFile writes data to a file in a temporary directory and
// returns its path.
func asyncImageFile(t testing.TB, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// asyncImageMem is an Open over an in-memory map that counts opens.
type asyncImageMem struct {
	mu    sync.Mutex
	files map[string][]byte
	opens map[string]int
	// block, if set, makes opens wait for ctx; started gets a value
	// for each blocked open and cancelled one for each it gave up.
	block     bool
	started   chan string
	cancelled chan string
}

func newAsyncImageMem(files map[string][]byte) *asyncImageMem {
	return &asyncImageMem{files: files, opens: map[string]int{},
		started: make(chan string, 16), cancelled: make(chan string, 16)}
}

func (m *asyncImageMem) open(ctx context.Context, src any) (io.ReadCloser, error) {
	s, _ := src.(string)
	m.mu.Lock()
	m.opens[s]++
	b, ok := m.files[s]
	block := m.block
	m.mu.Unlock()
	if block {
		m.started <- s
		<-ctx.Done()
		m.cancelled <- s
		return nil, ctx.Err()
	}
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (m *asyncImageMem) count(s string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.opens[s]
}

// joinCtx is a context whose joined channel closes on the first call to
// Done: lru's GetOrLoad calls it only once the caller waits on the
// load, so a test can tell that a caller has joined.
type joinCtx struct {
	context.Context
	once   sync.Once
	joined chan struct{}
}

func newJoinCtx(ctx context.Context) *joinCtx {
	return &joinCtx{Context: ctx, joined: make(chan struct{})}
}

func (c *joinCtx) Done() <-chan struct{} {
	c.once.Do(func() { close(c.joined) })
	return c.Context.Done()
}

func asyncImageWait(t *testing.T, ch chan string) string {
	t.Helper()
	select {
	case s := <-ch:
		return s
	case <-time.After(10 * time.Second):
		t.Fatal("timed out")
		return ""
	}
}

func TestAsyncImageCacheLoadFile(t *testing.T) {
	p := asyncImageFile(t, "a.png", asyncImagePNG(t, 400, 200))
	c := NewImageCache(nil)
	full, err := c.Load(context.Background(), p, 0, 0)
	if err != nil || full.W != 400 || full.H != 200 {
		t.Fatalf("full: %v %v", full, err)
	}
	// Covers 64×64 (on the grid), aspect kept: 128×64.
	s, err := c.Load(context.Background(), p, 50, 50)
	if err != nil || s.W != 128 || s.H != 64 {
		t.Fatalf("small: %dx%d %v", s.W, s.H, err)
	}
	if got := s.At(10, 30).(color.RGBA); got.R < 200 || got.B > 50 {
		t.Fatalf("left pixel %v", got)
	}
	// The same grid cell is a cache hit: the same surface.
	if s2, _ := c.Load(context.Background(), p, 60, 40); s2 != s {
		t.Fatal("not shared")
	}
	// Never enlarged.
	if big, _ := c.Load(context.Background(), p, 1000, 1000); big.W != 400 {
		t.Fatalf("enlarged to %d", big.W)
	}
	if c.Len() != 3 || c.Bytes() != 4*(400*200*2+128*64) {
		t.Fatalf("Len %d Bytes %d", c.Len(), c.Bytes())
	}
	c.Remove(p)
	if c.Len() != 0 {
		t.Fatal("Remove")
	}
}

func TestAsyncImageCacheErrors(t *testing.T) {
	ctx := context.Background()
	c := NewImageCache(&ImageCacheOptions{MaxBytes: 100})
	if _, err := c.Load(ctx, 42, 0, 0); !errors.Is(err, ErrImageSource) {
		t.Fatalf("int source: %v", err)
	}
	if _, err := c.Load(ctx, []string{"x"}, 0, 0); !errors.Is(err, ErrImageSource) {
		t.Fatalf("slice source: %v", err)
	}
	if _, err := c.Load(ctx, nil, 0, 0); !errors.Is(err, ErrImageSource) {
		t.Fatalf("nil source: %v", err)
	}
	big := asyncImageFile(t, "big.png", asyncImagePNG(t, 64, 64))
	if _, err := c.Load(ctx, big, 0, 0); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxBytes: %v", err)
	}
	c = NewImageCache(&ImageCacheOptions{MaxPixels: 64*64 - 1})
	if _, err := c.Load(ctx, big, 0, 0); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxPixels: %v", err)
	}
	junk := asyncImageFile(t, "junk.png", []byte("not a picture"))
	if _, err := c.Load(ctx, junk, 0, 0); err == nil {
		t.Fatal("junk decoded")
	}
	if c.Len() != 0 {
		t.Fatal("errors cached")
	}
}

func TestAsyncImageCacheBounded(t *testing.T) {
	files := map[string][]byte{}
	for _, n := range []string{"a", "b", "c"} {
		files[n] = asyncImagePNG(t, 64, 64) // 16 KiB decoded
	}
	m := newAsyncImageMem(files)
	c := NewImageCache(&ImageCacheOptions{Open: m.open, MaxCacheBytes: 2 * 64 * 64 * 4})
	for _, n := range []string{"a", "b", "c", "a"} {
		if _, err := c.Load(context.Background(), n, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	if c.Len() != 2 || c.Bytes() > 2*64*64*4 {
		t.Fatalf("Len %d Bytes %d", c.Len(), c.Bytes())
	}
	if m.count("a") != 2 || m.count("c") != 1 {
		t.Fatalf("opens a=%d c=%d: a should have been evicted once", m.count("a"), m.count("c"))
	}
}

func TestAsyncImageCacheSharedLoad(t *testing.T) {
	m := newAsyncImageMem(map[string][]byte{"a": asyncImagePNG(t, 8, 8)})
	m.block = true
	c := NewImageCache(&ImageCacheOptions{Open: m.open})
	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel1()
	defer cancel2()
	var wg sync.WaitGroup
	var joined []chan struct{}
	for _, ctx := range []context.Context{ctx1, ctx2} {
		jc := newJoinCtx(ctx)
		joined = append(joined, jc.joined)
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Load(jc, "a", 0, 0)
		}()
	}
	// Both callers wait on the one flight before the first gives up.
	for _, j := range joined {
		select {
		case <-j:
		case <-time.After(10 * time.Second):
			t.Fatal("caller did not join")
		}
	}
	asyncImageWait(t, m.started)
	cancel1()
	select {
	case <-m.cancelled:
		t.Fatal("load cancelled while a caller still waits")
	case <-time.After(50 * time.Millisecond):
	}
	cancel2()
	asyncImageWait(t, m.cancelled)
	wg.Wait()
	if m.count("a") != 1 {
		t.Fatalf("%d opens for one picture", m.count("a"))
	}
}

func TestAsyncImageCacheOrientation(t *testing.T) {
	// A 400×200 JPEG, left half red, stored turned: orientation 6 shows
	// it rotated 90° clockwise, 200×400 with red on top.
	src := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			c := color.NRGBA{255, 0, 0, 255}
			if x >= 200 {
				c = color.NRGBA{0, 0, 255, 255}
			}
			src.SetNRGBA(x, y, c)
		}
	}
	var raw, b bytes.Buffer
	if err := jpeg.Encode(&raw, src, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	if err := meta.Rewrite(&b, &raw, meta.Edit{EXIF: meta.OrientationEXIF(6)}); err != nil {
		t.Fatal(err)
	}
	p := asyncImageFile(t, "o.jpg", b.Bytes())
	c := NewImageCache(nil)
	s, err := c.Load(context.Background(), p, 0, 0)
	if err != nil || s.W != 200 || s.H != 400 {
		t.Fatalf("%v %v", s, err)
	}
	if top := s.At(100, 50).(color.RGBA); top.R < 200 || top.B > 60 {
		t.Fatalf("top %v, want red", top)
	}
	// Downsampled to cover a 32×32 cell: 32×64, still upright.
	s, err = c.Load(context.Background(), p, 32, 32)
	if err != nil || s.W != 32 || s.H != 64 {
		t.Fatalf("small %dx%d %v", s.W, s.H, err)
	}
}

// asyncImageTransport is an http.RoundTripper that answers every
// request with body, without a network.
type asyncImageTransport struct{ body []byte }

func (rt asyncImageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK",
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{},
		Body: io.NopCloser(bytes.NewReader(rt.body)), ContentLength: int64(len(rt.body)),
		Request: req}, nil
}

func TestAsyncImageCacheHTTP(t *testing.T) {
	data := asyncImagePNG(t, 16, 16)
	client := &http.Client{Transport: asyncImageTransport{body: data}}
	const url = "https://images.invalid/avatar.png"
	c := NewImageCache(&ImageCacheOptions{Open: func(ctx context.Context, src any) (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.(string), nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		return resp.Body, nil
	}})
	s, err := c.Load(context.Background(), url, 0, 0)
	if err != nil || s.W != 16 {
		t.Fatalf("%v %v", s, err)
	}
	done := make(chan image.Image, 1)
	c.LoadAsync(context.Background(), url, func(img image.Image) { done <- img })
	select {
	case img := <-done:
		if img != image.Image(s) {
			t.Fatal("LoadAsync did not share the cached picture")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("LoadAsync")
	}
}

// asyncImageFrame runs frames until a's load has ended.
func asyncImageFrame(t *testing.T, r *Root, a *AsyncImage) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for a.Loading() {
		if time.Now().After(deadline) {
			t.Fatal("load did not end")
		}
		time.Sleep(time.Millisecond)
		r.Frame()
	}
}

func TestAsyncImageWidgetLoads(t *testing.T) {
	defer noLeak(t)()
	m := newAsyncImageMem(map[string][]byte{"a": asyncImagePNG(t, 600, 300)})
	c := NewImageCache(&ImageCacheOptions{Open: m.open})
	a := NewAsyncImage("a")
	a.Cache = c
	a.Fit = FitCover
	var loads []error
	a.OnLoad = func(err error) { loads = append(loads, err) }
	r, _ := newTestRoot(t, 300, 100, a)
	if a.Loading() || m.count("a") != 0 {
		t.Fatal("loaded before painted")
	}
	r.Frame()
	if !a.Loading() || len(r.Tasks()) != 1 {
		t.Fatal("no load after the first paint")
	}
	asyncImageFrame(t, r, a)
	if !a.Loaded() || a.Err() != nil || len(loads) != 1 || loads[0] != nil {
		t.Fatalf("loaded %v err %v loads %v", a.Loaded(), a.Err(), loads)
	}
	// Downsampled to cover 320×128 device pixels (300×100 on the grid).
	if a.pic.W != 320 || a.pic.H != 160 {
		t.Fatalf("picture %dx%d", a.pic.W, a.pic.H)
	}
	fb := r.host.(*testHost).Framebuffer()
	r.Paint(fb)
	if px := fb.At(20, 50).(color.RGBA); px.R < 200 || px.B > 50 {
		t.Fatalf("left %v, want red", px)
	}
	if px := fb.At(280, 50).(color.RGBA); px.B < 200 || px.R > 50 {
		t.Fatalf("right %v, want blue", px)
	}

	// A second image of the same source and size is a cache hit: shown
	// at its first paint, with no task and no OnLoad.
	b := NewAsyncImage("a")
	b.Cache = c
	b.OnLoad = func(error) { t.Error("OnLoad for a cache hit") }
	r.SetContent(b)
	r.Frame()
	if !b.Loaded() || b.Loading() || m.count("a") != 1 {
		t.Fatalf("cache hit: loaded %v loading %v opens %d", b.Loaded(), b.Loading(), m.count("a"))
	}
}

func TestAsyncImageWidgetCancel(t *testing.T) {
	defer noLeak(t)()
	m := newAsyncImageMem(map[string][]byte{})
	m.block = true
	a := NewAsyncImage("a")
	a.Cache = NewImageCache(&ImageCacheOptions{Open: m.open})
	a.OnLoad = func(err error) { t.Errorf("OnLoad(%v) for a cancelled load", err) }
	r, _ := newTestRoot(t, 100, 100, a)
	r.Frame()
	asyncImageWait(t, m.started)

	// Leaving the tree cancels.
	r.SetContent(NewLabel("x"))
	asyncImageWait(t, m.cancelled)
	if a.Loading() {
		t.Fatal("still loading after detach")
	}
	r.Frame()

	// Back in the tree, it loads again; SetSource cancels that load and
	// starts the next at the next paint.
	r.SetContent(a)
	r.Frame()
	asyncImageWait(t, m.started)
	a.SetSource("b")
	if s := asyncImageWait(t, m.cancelled); s != "a" {
		t.Fatalf("cancelled %q", s)
	}
	r.Frame()
	if s := asyncImageWait(t, m.started); s != "b" {
		t.Fatalf("started %q", s)
	}
	r.Frame()
	if a.Loaded() || !a.Loading() {
		t.Fatal("state while b loads")
	}
	a.SetSource(nil)
	asyncImageWait(t, m.cancelled)
	for len(r.Tasks()) > 0 {
		time.Sleep(time.Millisecond)
		r.Frame()
	}
}

func TestAsyncImageWidgetFails(t *testing.T) {
	defer noLeak(t)()
	m := newAsyncImageMem(map[string][]byte{"bad": []byte("junk")})
	a := NewAsyncImage("bad")
	a.Cache = NewImageCache(&ImageCacheOptions{Open: m.open})
	ph := gfx.NewSurface(4, 4)
	for i := range ph.Pix {
		ph.Pix[i] = 0xff // white
	}
	a.Placeholder = ph
	var loads []error
	a.OnLoad = func(err error) { loads = append(loads, err) }
	r, _ := newTestRoot(t, 50, 50, a)
	r.Frame()
	asyncImageFrame(t, r, a)
	if a.Err() == nil || a.Loaded() || len(loads) != 1 || loads[0] == nil {
		t.Fatalf("err %v loads %v", a.Err(), loads)
	}
	// Not retried at the same size.
	a.Invalidate()
	r.Frame()
	if a.Loading() || m.count("bad") != 1 {
		t.Fatal("retried a failed load")
	}
	fb := r.host.(*testHost).Framebuffer()
	r.Paint(fb)
	if px := fb.At(25, 25).(color.RGBA); px != (color.RGBA{255, 255, 255, 255}) {
		t.Fatalf("placeholder pixel %v", px)
	}
	// Reload tries again.
	a.Reload()
	r.Frame()
	asyncImageFrame(t, r, a)
	if m.count("bad") != 2 {
		t.Fatalf("Reload opened %d times", m.count("bad"))
	}
}

// FuzzAsyncImageDecode feeds hostile bytes to an ImageCache: it must
// fail or return a picture within its limits, never panic or hang.
func FuzzAsyncImageDecode(f *testing.F) {
	f.Add(asyncImagePNG(f, 4, 4))
	f.Add([]byte("GIF89a"))
	f.Add([]byte{0xff, 0xd8, 0xff, 0xe1, 0, 8, 'E', 'x', 'i', 'f', 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		m := newAsyncImageMem(map[string][]byte{"x": data})
		c := NewImageCache(&ImageCacheOptions{Open: m.open, MaxBytes: 1 << 16, MaxPixels: 1 << 16})
		for _, sz := range [][2]int{{0, 0}, {16, 16}} {
			s, err := c.Load(context.Background(), "x", sz[0], sz[1])
			if err == nil && (s.W*s.H > 1<<16 || s.W <= 0 || s.H <= 0) {
				t.Fatalf("%dx%d picture", s.W, s.H)
			}
		}
	})
}

// A load that ends after SetSource changed the source is not shown.
func TestAsyncImageWidgetStaleLoad(t *testing.T) {
	defer noLeak(t)()
	m := newAsyncImageMem(map[string][]byte{"a": asyncImagePNG(t, 8, 8)})
	blockB := newAsyncImageMem(nil)
	blockB.block = true
	open := func(ctx context.Context, src any) (io.ReadCloser, error) {
		if src == "b" {
			return blockB.open(ctx, src)
		}
		return m.open(ctx, src)
	}
	a := NewAsyncImage("a")
	a.Cache = NewImageCache(&ImageCacheOptions{Open: open})
	a.OnLoad = func(err error) { t.Errorf("OnLoad(%v) for a replaced load", err) }
	r, _ := newTestRoot(t, 50, 50, a)
	r.Frame()
	ta := a.task
	if ta == nil {
		t.Fatal("no load")
	}
	select {
	case <-ta.Done(): // a's load has returned; its OnDone is not yet run
	case <-time.After(10 * time.Second):
		t.Fatal("load of a did not end")
	}
	a.SetSource("b")
	r.Frame() // runs a's OnDone, and starts b's load
	asyncImageWait(t, blockB.started)
	if a.Loaded() || a.pic != nil {
		t.Fatal("showed a after SetSource(b)")
	}
	if !a.Loading() || a.task == ta {
		t.Fatal("b's load was lost")
	}
	a.SetSource(nil)
	asyncImageWait(t, blockB.cancelled)
	for len(r.Tasks()) > 0 {
		time.Sleep(time.Millisecond)
		r.Frame()
	}
}

// At most maxImageLoads sources are open at once, so the encoded bytes
// held are bounded.
func TestAsyncImageCacheLoadSlots(t *testing.T) {
	m := newAsyncImageMem(map[string][]byte{})
	m.block = true
	c := NewImageCache(&ImageCacheOptions{Open: m.open})
	ctx, cancel := context.WithCancel(context.Background())
	n := maxImageLoads()
	var wg sync.WaitGroup
	for i := range n + 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Load(ctx, string(rune('a'+i)), 0, 0)
		}()
	}
	for range n {
		asyncImageWait(t, m.started)
	}
	select {
	case s := <-m.started:
		t.Fatalf("open of %q past %d slots", s, n)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	wg.Wait()
	if n < 1 || n > 4 {
		t.Fatalf("maxImageLoads %d", n)
	}
}
