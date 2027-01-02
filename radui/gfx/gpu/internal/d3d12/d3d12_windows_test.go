//go:build amd64 || arm64

package d3d12

import (
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device/devicetest"
)

// RADUI_GPU_TEST=need says that there must be a card or Microsoft's program
// that stands for one. Another value is a part of the name of the card to use.
var need = os.Getenv("RADUI_GPU_TEST")

// open opens the first card, or the program that stands for one. What the
// debug layer finds is an error, where it is installed.
func open(t testing.TB) *Device {
	t.Helper()
	return openFor(t, false)
}

func openFor(t testing.TB, windows bool) *Device {
	t.Helper()
	o := Options{Software: true, Windows: windows}
	if need != "need" {
		o.Name = need
	}
	var mu sync.Mutex
	o.Log = func(s string) { mu.Lock(); t.Error(s); mu.Unlock() }
	d, err := Open(o)
	if err != nil {
		if need != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	t.Cleanup(d.Close)
	return d
}

func TestDevice(t *testing.T) {
	d := open(t)
	t.Logf("%+v, debug layer %v", d.Info(), d.messages != 0)
	devicetest.Run(t, func(t testing.TB) device.Device { return open(t) })
}

// A frame that was large once gives its memory back, and frames are used
// again.
func TestShrink(t *testing.T) {
	d := open(t)
	f := devicetest.Frame(t, d)
	f.Texels.Append(20 << 20)
	f.Paints.Append(5 << 20)
	d.Drop(f)
	large := f
	for i := range 210 {
		f := devicetest.Frame(t, d)
		if f != large {
			t.Fatal("not the same frame again")
		}
		if n := f.Texels.Cap(); (n >= 20<<20) != (i <= 101) && i != 101 {
			t.Fatalf("%d bytes after %d small frames", n, i)
		}
		if k := devicetest.Submit(t, d, f); !k.Wait(10 * time.Second) {
			t.Fatal("a frame takes too long")
		}
	}
	if n := len(large.Private.(*frame).streams[paints].mem); n >= 5<<20 {
		t.Errorf("%d bytes of paints are kept", n)
	}
}

// Several large frames under way at once and then one at a time: all of them
// give their memory back, not only the one that is used again.
func TestShrinkResting(t *testing.T) {
	d := open(t)
	var large []*device.Frame
	for range 3 {
		f := devicetest.Frame(t, d)
		f.Texels.Append(9 << 20)
		large = append(large, f)
	}
	for _, f := range large {
		devicetest.Submit(t, d, f)
	}
	for range 200 {
		if !devicetest.Submit(t, d, devicetest.Frame(t, d)).Wait(10 * time.Second) {
			t.Fatal("a frame takes too long")
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	held := 0
	for _, f := range d.free {
		held += f.held()
	}
	if held > 4<<20 {
		t.Errorf("%d MB are still held after 200 small frames", held>>20)
	}
}

// When no frame follows, the memory of a large one and the texture for copies
// inside one go back by themselves.
func TestShrinkAtRest(t *testing.T) {
	d := open(t)
	d.mu.Lock()
	d.restIn = 50 * time.Millisecond
	d.mu.Unlock()
	x := devicetest.Texture(t, d, device.BGRA8, 1500, 1500, true)
	held := func() (n int) {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, f := range slices.Concat(d.free, d.flying) {
			n += f.held()
		}
		if d.scratch[device.BGRA8] != nil || len(d.graves) > 0 {
			n += large
		}
		return n
	}
	for i := range 2 { // and it can be used again
		f := devicetest.Frame(t, d)
		b := f.Upload(x, devicetest.Whole(x), false)
		for j := range b {
			b[j] = byte(255 - i*(3-j%4)) // an opaque colour
		}
		f.Copy(x, image.Pt(800, 800), x, image.Rect(0, 0, 700, 700))
		devicetest.Submit(t, d, f)
		for end := time.Now().Add(time.Minute); held() > large; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("still %d bytes", held())
			}
		}
	}
	if got := devicetest.Read(t, d, x).Pixel(1499, 1499); got != gfx.RGB(254, 253, 252) {
		t.Errorf("%v", got)
	}
}

// The texture for copies inside one goes back when there are no more of them.
func TestShrinkCopies(t *testing.T) {
	d := open(t)
	x := devicetest.Texture(t, d, device.BGRA8, 100, 100, true)
	have := func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.scratch[device.BGRA8] != nil }
	f := devicetest.Frame(t, d)
	f.Copy(x, image.Pt(50, 50), x, image.Rect(0, 0, 40, 40))
	devicetest.Submit(t, d, f)
	if !have() {
		t.Fatal("there is no texture for the copy")
	}
	for range 2 * often {
		devicetest.Submit(t, d, devicetest.Frame(t, d)).Wait(10 * time.Second)
	}
	if have() {
		t.Error("the texture is still there")
	}
}

// Memory of textures goes back when the card is done with them, and is used
// for the next ones, whose pixels are what the frame draws all the same.
func TestTextureMemory(t *testing.T) {
	d := open(t)
	for i := range 60 {
		var list []device.Texture
		f := devicetest.Frame(t, d)
		for k := range 12 {
			// Targets and others, large and small.
			x := devicetest.Texture(t, d, device.BGRA8, 100+90*k, 300, k%2 == 0)
			c := gfx.RGB(uint8(i), uint8(k), 7)
			if k%2 == 0 {
				f.Pass(x, device.Clear, [4]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, 1})
			} else {
				up := f.Upload(x, devicetest.Whole(x), k%4 == 1)
				for at := 0; at < len(up); at += 4 {
					up[at], up[at+1], up[at+2], up[at+3] = c.B, c.G, c.R, c.A
				}
			}
			list = append(list, x)
		}
		devicetest.Submit(t, d, f)
		if i%20 == 19 {
			for k, x := range list {
				s := devicetest.Read(t, d, x)
				for _, at := range []image.Point{{0, 0}, {s.W - 1, 0}, {50, 150}, {s.W - 1, s.H - 1}} {
					if got, want := s.Pixel(at.X, at.Y), gfx.RGB(uint8(i), uint8(k), 7); got != want {
						t.Fatalf("round %d, texture %d at %v: %v, want %v", i, k, at, got, want)
					}
				}
			}
		}
		for _, x := range list {
			x.Free()
			x.Free()
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.idle(d.last, 10*time.Second) {
		t.Fatal("the card isn't done")
	}
	if err := d.collect(); err != nil {
		t.Fatal(err)
	}
	if len(d.graves) > 0 || len(d.live) > 0 {
		t.Errorf("%d textures wait to be freed, %d are in use", len(d.graves), len(d.live))
	}
	for _, a := range []*arena{&d.textures, &d.targets} {
		if len(a.blocks) != 1 || !a.blocks[0].empty() {
			t.Errorf("%d heaps are left, want an empty one", len(a.blocks))
		}
	}
	if n := len(d.views.free) + 1 + len(d.free); n%256 != 0 { // each frame has one
		t.Errorf("%d descriptors are free or in use", n)
	}
}

// stall has the card wait until the function that it returns is called.
func stall(t testing.TB, d *Device) (release func()) {
	t.Helper()
	x, err := d.newFence(0)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.queue.try("Wait", cmdWait, uintptr(x), 1); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release = func() { once.Do(func() { x.call(fenceSignal, 1) }) }
	t.Cleanup(func() { release(); x.release() })
	return release
}

// With many frames in flight Ready says that the next should wait. With some
// more NewFrame waits, and gives up after a while. Others can use the device
// meanwhile.
func TestBusy(t *testing.T) {
	d := open(t)
	d.lim.slot = 200 * time.Millisecond
	release := stall(t, d)
	var list []device.Ticket
	for i := range maxFlying + extra {
		if ok, err := d.Ready(nil, nil); ok != (i < maxFlying) || err != nil {
			t.Fatalf("Ready = %v, %v with %d frames in flight", ok, err, len(d.flying))
		}
		list = append(list, devicetest.Submit(t, d, devicetest.Frame(t, d)))
	}
	if list[0].Done() || list[0].Wait(10*time.Millisecond) {
		t.Fatal("a frame is done that the card can't have drawn")
	}
	woken := make(chan int, 4)
	for i, caller := range []int{1, 2, 1} { // the third call replaces the first
		if ok, err := d.Ready(caller, func() { woken <- i }); ok || err != nil {
			t.Fatalf("Ready = %v, %v with all frames in flight", ok, err)
		}
	}
	if ok, err := d.Drawn(list[1], 1, func() { woken <- 4 }); ok || err != nil {
		t.Fatalf("Drawn = %v, %v", ok, err)
	}
	start := time.Now()
	others := make(chan time.Duration)
	go func() {
		time.Sleep(d.lim.slot / 4)
		start := time.Now()
		if _, err := d.Ready(3, nil); err != nil {
			t.Error(err)
		}
		others <- time.Since(start)
	}()
	_, err := d.NewFrame()
	if took := <-others; took > d.lim.slot/2 {
		t.Errorf("another caller had to wait for %v", took)
	}
	if took := time.Since(start); !errors.Is(err, device.ErrBusy) || took < d.lim.slot || took > 2*time.Second {
		t.Errorf("NewFrame = %v after %v", err, took)
	}
	for sum := 0; sum < 1+2+4; {
		select {
		case i := <-woken:
			if i == 0 {
				t.Error("a function that was replaced is called")
			}
			sum += i
		case <-time.After(5 * time.Second):
			t.Fatal("not everybody is told when to ask again")
		}
	}
	release()
	for _, k := range list {
		if !k.Wait(10 * time.Second) {
			t.Fatal("a frame isn't drawn")
		}
	}
	if ok, err := d.Ready(nil, nil); !ok || err != nil {
		t.Errorf("Ready = %v, %v when the frames are done", ok, err)
	}
	if ok, err := d.Drawn(list[1], 1, nil); !ok || err != nil {
		t.Errorf("Drawn = %v, %v when the frames are done", ok, err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.wakers) > 0 || len(d.flying) > 0 {
		t.Errorf("%d wakers and %d frames are left", len(d.wakers), len(d.flying))
	}
}

// A card that never finishes a frame is a lost one. Closing it doesn't take
// away what it may still use.
func TestSlow(t *testing.T) {
	d := open(t)
	stall(t, d)
	k := devicetest.Submit(t, d, devicetest.Frame(t, d))
	d.lim.frame, d.lim.slot = time.Millisecond, 50*time.Millisecond
	time.Sleep(5 * time.Millisecond)
	if _, err := d.Drawn(k, nil, nil); err == nil || !strings.Contains(err.Error(), "didn't draw") || d.Err() == nil {
		t.Errorf("Drawn = %v, Err = %v", err, d.Err())
	}
	d.Close()
	if d.fence == 0 {
		t.Error("the device is released while the card may use it")
	}
}

// The time in which the computer slept doesn't make a frame slow.
func TestSlept(t *testing.T) {
	d := open(t)
	release := stall(t, d)
	k := devicetest.Submit(t, d, devicetest.Frame(t, d))
	d.mu.Lock()
	d.looked = time.Now().Add(-8 * time.Hour)
	d.mu.Unlock()
	if done, err := d.Drawn(k, nil, nil); done || err != nil {
		t.Errorf("Drawn = %v, %v", done, err)
	}
	if idle, err := d.Idle(); idle || err != nil {
		t.Errorf("Idle = %v, %v", idle, err)
	}
	release()
	if !k.Wait(10 * time.Second) {
		t.Fatal("a frame isn't drawn")
	}
	if idle, err := d.Idle(); !idle || err != nil {
		t.Errorf("Idle = %v, %v when the frame is done", idle, err)
	}
}

// When the card is gone everything returns an error, and nobody waits for
// it any more.
func TestLost(t *testing.T) {
	d := open(t)
	x := devicetest.Texture(t, d, device.BGRA8, 10, 10, true)
	pending := devicetest.Frame(t, d)
	pending.Pass(x, device.Discard, [4]float32{})
	release := stall(t, d)
	var list []device.Ticket
	for range maxFlying {
		list = append(list, devicetest.Submit(t, d, devicetest.Frame(t, d)))
	}
	woken := make(chan bool, 1)
	if ok, err := d.Ready(nil, func() { woken <- true }); ok || err != nil {
		t.Fatalf("Ready = %v, %v", ok, err)
	}
	time.AfterFunc(50*time.Millisecond, func() { d.Lose(errors.New("the test took it")) })
	start := time.Now()
	if !list[0].Wait(10 * time.Second) {
		t.Error("the frames of a lost device aren't done")
	}
	<-woken
	if took := time.Since(start); took > 900*time.Millisecond {
		t.Errorf("found out after %v", took)
	}
	if !list[1].Done() {
		t.Error("the frames of a lost device aren't done")
	}
	if _, err := d.Submit(pending); err == nil {
		t.Error("Submit worked")
	}
	if _, err := d.NewFrame(); err == nil {
		t.Error("NewFrame worked")
	}
	if _, err := d.NewTexture(device.R8, 1, 1, false); err == nil {
		t.Error("NewTexture worked")
	}
	if err := d.Read(x, devicetest.Whole(x), make([]byte, 400), 40); err == nil {
		t.Error("Read worked")
	}
	if ok, err := d.Ready(nil, nil); ok || err == nil || !strings.Contains(err.Error(), "the test took it") {
		t.Errorf("Ready = %v, %v", ok, err)
	}
	d.Drop(pending)
	release()
	d.Close()
	d.Close()
	x.Free()
	if !list[1].Done() || !list[2].Wait(time.Second) {
		t.Error("the frames of a closed device aren't done")
	}
}

// Devices can be closed while others use them.
func TestCloseBusy(t *testing.T) {
	for range 5 {
		d := open(t)
		var wg sync.WaitGroup
		for range 3 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					x, err := d.NewTexture(device.BGRA8, 20, 20, true)
					if err != nil {
						return
					}
					f, err := d.NewFrame()
					if err != nil {
						return
					}
					devicetest.Fill(f, f.Pass(x, device.Discard, [4]float32{}), devicetest.Whole(x), devicetest.Whole(x), gfx.RGB(1, 2, 3), device.Over)
					if k, err := d.Submit(f); err != nil {
						return
					} else {
						k.Wait(time.Second)
					}
					x.Free()
				}
			}()
		}
		time.Sleep(20 * time.Millisecond)
		d.Close()
		wg.Wait()
	}
}

// Close doesn't wait for Direct3D 11, which may be lost and then never says
// that it has read the last picture.
func TestCloseUnread(t *testing.T) {
	d := open(t)
	var err error
	d.screen = &screen{}
	if d.screen.back, err = d.newFence(0); err != nil {
		t.Fatal(err)
	}
	x, y := devicetest.Texture(t, d, device.BGRA8, 50, 50, false), devicetest.Texture(t, d, device.BGRA8, 50, 50, true)
	x.(*texture).shared = &shared{read: 1, texture: noTexture{}}
	f := devicetest.Frame(t, d)
	f.Pass(y, device.Clear, [4]float32{1, 1, 1, 1})
	f.Copy(x, image.Point{}, y, devicetest.Whole(y))
	k := devicetest.Submit(t, d, f)
	if k.Wait(50 * time.Millisecond) {
		t.Fatal("the frame doesn't wait for the picture to be read")
	}
	if d.Close(); d.dev != 0 {
		t.Error("the device isn't released")
	}
}

type noTexture struct{ device.Texture }

func (noTexture) Free() {}

func TestOpen(t *testing.T) {
	if _, err := Open(Options{Software: true, Name: "no such card"}); err == nil || !strings.Contains(err.Error(), "no such card") {
		t.Errorf("Open = %v", err)
	}
}

// The structs are as large as Direct3D's.
func TestLayout(t *testing.T) {
	for _, x := range []struct {
		name      string
		got, want uintptr
	}{
		{"D3D12_RESOURCE_DESC", unsafe.Sizeof(resourceDesc{}), 56},
		{"D3D12_HEAP_DESC", unsafe.Sizeof(heapDesc{}), 48},
		{"D3D12_RESOURCE_BARRIER", unsafe.Sizeof(barrier{}), 32},
		{"D3D12_TEXTURE_COPY_LOCATION", unsafe.Sizeof(copyLocation{}), 48},
		{"D3D12_ROOT_PARAMETER", unsafe.Sizeof(rootParameter{}), 32},
		{"D3D12_ROOT_SIGNATURE_DESC", unsafe.Sizeof(rootSignatureDesc{}), 40},
		{"D3D12_SHADER_RESOURCE_VIEW_DESC", unsafe.Sizeof(resourceView{}), 40},
		{"D3D12_GRAPHICS_PIPELINE_STATE_DESC", unsafe.Sizeof(pipelineDesc{}), 656},
		{"D3D12_INPUT_ELEMENT_DESC", unsafe.Sizeof(inputElement{}), 32},
		{"D3D12_INFO_QUEUE_FILTER", unsafe.Sizeof(infoFilter{}), 96},
	} {
		if x.got != x.want {
			t.Errorf("%s has %d bytes, want %d", x.name, x.got, x.want)
		}
	}
}

// Direct3D 11 sees each picture as Direct3D 12 drew it, and none is drawn over
// before it was read, though nobody waits for the card in between.
func TestShared(t *testing.T) {
	d := openFor(t, true)
	s := d.screen
	size := image.Pt(300, 200)
	x, err := d.newShared(size)
	if err != nil {
		t.Fatal(err)
	}
	canvas := devicetest.Texture(t, d, device.BGRA8, size.X, size.Y, true)
	const n = 8
	var copies [n]device.Texture // there
	for i := range copies {
		if copies[i], err = s.dev.NewTexture(device.BGRA8, size.X, size.Y, false); err != nil {
			t.Fatal(err)
		}
	}
	shade := func(i int) gfx.Color { return gfx.RGB(uint8(20*i), 255, uint8(i)) }
	for i := range copies {
		f := devicetest.Frame(t, d)
		p := f.Pass(canvas, device.Discard, [4]float32{})
		for range 20 { // so that it takes a while
			devicetest.Fill(f, p, devicetest.Whole(canvas), devicetest.Whole(canvas), gfx.RGBA(1, 2, 3, 100), device.Over)
		}
		devicetest.Fill(f, p, devicetest.Whole(canvas), devicetest.Whole(canvas), shade(i), device.Replace)
		f.Copy(x, image.Point{}, canvas, devicetest.Whole(canvas))
		k := devicetest.Submit(t, d, f)
		if err := s.fences.Wait(k.(ticket).n); err != nil {
			t.Fatal(err)
		}
		g, err := s.dev.NewFrame()
		if err != nil {
			t.Fatal(err)
		}
		g.Copy(copies[i], image.Point{}, x.shared.texture, devicetest.Whole(canvas))
		if _, err := s.dev.Submit(g); err != nil {
			t.Fatal(err)
		}
		s.last++
		if err := s.fences.Signal(s.last); err != nil {
			t.Fatal(err)
		}
		s.fences.Flush()
		x.shared.read = s.last
	}
	for i, c := range copies {
		got := gfx.NewSurface(size.X, size.Y)
		if err := s.dev.Read(c, devicetest.Whole(c), got.Pix, got.Stride); err != nil {
			t.Fatal(err)
		}
		for _, at := range []image.Point{{0, 0}, {299, 0}, {150, 100}, {299, 199}} {
			if got, want := got.Pixel(at.X, at.Y), shade(i); got != want {
				t.Errorf("picture %d at %v: %v, want %v", i, at, got, want)
			}
		}
	}
	if got := devicetest.Read(t, d, x).Pixel(5, 5); got != shade(n-1) {
		t.Errorf("%v, want %v", got, shade(n-1))
	}
}

// testWindow makes a window that doesn't show.
func testWindow(t testing.TB) uintptr {
	t.Helper()
	user := win32.NewDLL("user32.dll")
	h, _, err := user.Proc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(win32.UTF16Ptr("STATIC"))), 0,
		0x80000000, 0, 0, 200, 100, 0, 0, 0, 0) // WS_POPUP
	if h == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() { user.Proc("DestroyWindow").Call(h) })
	return h
}

// A window that gets another size shows its frames all the same, also after a
// step so small that the picture is large enough. As the helper process does,
// the test frees the picture of the size before.
func TestChainResize(t *testing.T) {
	d := openFor(t, true)
	c, err := d.NewChain(testWindow(t), image.Pt(200, 100), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	canvas := devicetest.Texture(t, d, device.BGRA8, 700, 500, true)
	for _, size := range []image.Point{{200, 100}, {210, 104}, {211, 105}, {600, 400}, {601, 401}, {90, 50}} {
		old := c.Texture()
		if err := c.Resize(size); err != nil {
			t.Fatal(err)
		}
		if size.X != 200 {
			old.Free()
		}
		f := devicetest.Frame(t, d)
		f.Pass(canvas, device.Clear, [4]float32{0, 1, 0, 1})
		f.Copy(c.Texture(), image.Point{}, canvas, image.Rectangle{Max: size})
		k := devicetest.Submit(t, d, f)
		if err := c.Show(k, nil); err != nil {
			t.Fatalf("%v: %v", size, err)
		}
	}
	if err := c.Finish(10 * time.Second); err != nil {
		t.Fatal(err)
	}
}

// While Direct3D 11 is behind, a picture is missed and not lost: the next Show
// has all of it.
func TestShowBusy(t *testing.T) {
	d := openFor(t, true)
	s := d.screen
	size := image.Pt(200, 100)
	w, err := d.NewChain(testWindow(t), size, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	c := w.(*chain)
	canvas := devicetest.Texture(t, d, device.BGRA8, size.X, size.Y, true)
	draw := func(color gfx.Color) device.Ticket {
		f := devicetest.Frame(t, d)
		devicetest.Fill(f, f.Pass(canvas, device.Discard, [4]float32{}), devicetest.Whole(canvas), devicetest.Whole(canvas), color, device.Replace)
		f.Copy(c.Texture(), image.Point{}, canvas, devicetest.Whole(canvas))
		return devicetest.Submit(t, d, f)
	}
	red, green := gfx.RGB(255, 0, 0), gfx.RGB(0, 255, 0)
	if err := c.Show(draw(red), nil); err != nil {
		t.Fatal(err)
	}
	k := draw(green)
	// It waits for a frame that comes later, with as many of its own as it
	// takes, which are as many as here.
	if err := s.fences.Wait(k.(ticket).n + 1); err != nil {
		t.Fatal(err)
	}
	for range maxFlying + extra {
		devicetest.Submit(t, s.dev, devicetest.Frame(t, s.dev))
	}
	if err := c.Show(k, []image.Rectangle{image.Rect(0, 0, 9, 9)}); err != nil {
		t.Fatal(err)
	}
	if !c.Missed() {
		t.Fatal("the picture isn't missed")
	}
	devicetest.Submit(t, d, devicetest.Frame(t, d))
	if err := c.Show(nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := devicetest.Read(t, s.dev, c.there.Texture()); c.due || got.Pixel(5, 5) != green || got.Pixel(150, 50) != green {
		t.Errorf("%v and %v are shown, due: %v", got.Pixel(5, 5), got.Pixel(150, 50), c.due)
	}
}

// Copies to targets are drawn, and give the same pixels as others would. The
// frame has nothing else to draw, thus no instances either.
func TestDrawnCopy(t *testing.T) {
	d := open(t)
	const w, h = 90, 70
	rnd := rand.New(rand.NewPCG(3, 4))
	x, y := devicetest.Texture(t, d, device.BGRA8, w, h, true), devicetest.Texture(t, d, device.BGRA8, w, h, true)
	f := devicetest.Frame(t, d)
	for i, pix := 0, f.Upload(x, devicetest.Whole(x), false); i < w*h*4; i++ {
		pix[i] = uint8(rnd.Uint32())
	}
	devicetest.Submit(t, d, f)
	pictures := map[device.Texture]*gfx.Surface{x: devicetest.Read(t, d, x), y: gfx.NewSurface(w, h)}
	f = devicetest.Frame(t, d)
	for _, c := range []device.Copy{
		{Dst: y, Src: x, Rect: devicetest.Whole(x)},
		{Dst: y, At: image.Pt(3, 20), Src: x, Rect: image.Rect(50, 1, 81, 40)},
		{Dst: y, Src: y, Rect: image.Rect(50, 40, 85, 65)}, // inside itself
		{Dst: x, At: image.Pt(10, 10), Src: y, Rect: image.Rect(0, 0, 60, 60)},
		{Dst: y, At: image.Pt(30, 0), Src: x, Rect: image.Rect(0, 0, 60, 60)},
	} {
		f.Copy(c.Dst, c.At, c.Src, c.Rect)
		dst, src := pictures[c.Dst], pictures[c.Src]
		for i := range c.Rect.Dy() {
			copy(dst.Pix[(c.At.Y+i)*dst.Stride+4*c.At.X:][:4*c.Rect.Dx()], src.Pix[(c.Rect.Min.Y+i)*src.Stride+4*c.Rect.Min.X:])
		}
	}
	devicetest.Submit(t, d, f)
	for x, want := range pictures {
		devicetest.Same(t, devicetest.Read(t, d, x), want, 0)
	}
}

// BenchmarkCopies has a card copy and draw pictures of two sizes. What is
// done eight times in a frame tells the time of the work from that around it.
func BenchmarkCopies(b *testing.B) {
	run := func(b *testing.B, d device.Device, size image.Point) {
		x, y := devicetest.Texture(b, d, device.BGRA8, size.X, size.Y, true), devicetest.Texture(b, d, device.BGRA8, size.X, size.Y, true)
		var list []device.Instance
		for i := range 4000 { // as much detail as text has
			at := image.Pt(i%80*size.X/80, i/80*size.Y/50)
			list = append(list, device.Instance{X0: int16(at.X), Y0: int16(at.Y), X1: int16(at.X + 9), Y1: int16(at.Y + 17), Paint: 0xff000000 | uint32(i*7919)})
		}
		draw := func(f *device.Frame, l device.Load, c float32) {
			p := f.Pass(x, l, [4]float32{c, c, c, c})
			p.Draws = append(p.Draws, device.Draw{Blend: device.Over, Clip: devicetest.Whole(x), First: device.Add(&f.Instances, list...), Count: len(list)})
		}
		f := devicetest.Frame(b, d)
		draw(f, device.Clear, 1)
		devicetest.Submit(b, d, f).Wait(time.Minute)
		r := image.Rectangle{Min: image.Pt(0, 2), Max: size}
		for _, what := range []struct {
			name string
			do   func(f *device.Frame)
		}{
			{"scroll", func(f *device.Frame) {
				f.Copy(y, image.Point{}, x, r)
				f.Copy(x, image.Point{}, y, image.Rectangle{Max: r.Size()})
			}},
			{"draw", func(f *device.Frame) { draw(f, device.Keep, 0) }},
			{"clear to white", func(f *device.Frame) { draw(f, device.Clear, 1) }},
			{"clear to nothing", func(f *device.Frame) { draw(f, device.Clear, 0) }},
			{"draw and copy", func(f *device.Frame) { draw(f, device.Keep, 0); f.Copy(y, image.Point{}, x, devicetest.Whole(x)) }},
		} {
			for _, times := range []int{1, 8} {
				b.Run(fmt.Sprintf("%s/%d", what.name, times), func(b *testing.B) {
					for b.Loop() {
						f := devicetest.Frame(b, d)
						for range times {
							what.do(f)
						}
						devicetest.Submit(b, d, f).Wait(time.Minute)
					}
				})
			}
		}
	}
	name := need
	if name == "need" {
		name = ""
	}
	e, err := d3d11.Open(d3d11.Options{Software: true, Name: name})
	if err != nil {
		b.Skip(err)
	}
	defer e.Close()
	d, err := Open(Options{Software: true, Name: name})
	if err != nil {
		b.Skip(err)
	}
	defer d.Close()
	for _, size := range []image.Point{{3840, 2160}, {960, 540}} {
		b.Run(fmt.Sprintf("%d/d3d11", size.X), func(b *testing.B) { run(b, e, size) })
		b.Run(fmt.Sprintf("%d/d3d12", size.X), func(b *testing.B) { run(b, d, size) })
	}
}
