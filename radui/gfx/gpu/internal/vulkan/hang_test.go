//go:build linux && (amd64 || arm64)

package vulkan

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/chelper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/paint"
)

// asCard gives d the limits of a real card; those of the software driver
// are long.
func asCard(d *Device) { d.lim = cardLimits }

func helperPid(t *testing.T, d *Device) int {
	t.Helper()
	lib, err := d.p.Open("libc.so.6")
	if err != nil {
		t.Fatal(err)
	}
	fs, err := lib.Funcs("getpid")
	if err != nil {
		t.Fatal(err)
	}
	b := d.p.NewBatch()
	defer b.Free()
	pid := b.Call(fs[0])
	if err := b.Run(); err != nil {
		t.Fatal(err)
	}
	return int(pid.Int32())
}

// A helper that hangs, as one does with a driver that hangs, holds up no
// call for long, and the device is lost.
func TestHang(t *testing.T) {
	for name, call := range map[string]func(d *Device, pending *device.Frame) error{
		"NewFrame": func(d *Device, _ *device.Frame) error { _, err := d.NewFrame(); return err },
		"Submit":   func(d *Device, f *device.Frame) error { _, err := d.Submit(f); return err },
		"NewTexture": func(d *Device, _ *device.Frame) error {
			_, err := d.NewTexture(device.BGRA8, 64, 64, true)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := open(t)
			asCard(d)
			pid := helperPid(t, d)
			pending := newFrame(t, d)
			submit(t, d, newFrame(t, d)) // NewFrame asks for its fence
			if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
				t.Fatal(err)
			}
			defer syscall.Kill(pid, syscall.SIGKILL)
			start := time.Now()
			err := call(d, pending)
			if took := time.Since(start); err == nil || d.Err() == nil || took > 2*time.Second {
				t.Errorf("after %v: %v, the device: %v", took, err, d.Err())
			}
			start = time.Now()
			d.Close()
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("Close took %v", took)
			}
		})
	}
}

// NewFrame doesn't wait for the fences: a frame whose fence isn't signalled
// stays in flight, until it has been for too long.
func TestStaysInFlight(t *testing.T) {
	d := open(t)
	no := fakes(t, d, "fakeTimeout")[0]
	f := newFrame(t, d)
	submit(t, d, f)
	d.dv.WaitForFences = no
	g, err := d.NewFrame()
	if err != nil || len(d.flying) != 1 {
		t.Fatalf("NewFrame = %v with %d frames in flight", err, len(d.flying))
	}
	d.Drop(g)
	k := f.Private.(*frame)
	k.sent = k.sent.Add(-d.lim.frame)
	if _, err := d.NewFrame(); err == nil || !strings.Contains(err.Error(), "didn't draw") {
		t.Errorf("NewFrame = %v", err)
	}
}

// A frame that was drawn long ago, while nobody looked, isn't a slow one
// because the fence of the next frame follows a moment late.
func TestLateFence(t *testing.T) {
	d := open(t)
	f, g, h := newFrame(t, d), newFrame(t, d), newFrame(t, d)
	for _, k := range []*device.Frame{f, g, h} {
		if !submit(t, d, k).Wait(10 * time.Second) {
			t.Fatal("a frame isn't drawn")
		}
	}
	b := d.p.NewBatch()
	defer b.Free()
	p, info := chelper.New[fenceCreateInfo](b)
	*info = fenceCreateInfo{SType: 8} // not signalled
	q, made := chelper.New[uint64](b)
	b.Call(d.dv.CreateFence, d.dev, uint64(p), 0, uint64(q)).Check()
	if err := d.run(b, 0); err != nil {
		t.Fatal(err)
	}
	open := *made
	old, late := f.Private.(*frame), g.Private.(*frame)
	old.sent = old.sent.Add(-2 * d.lim.frame)
	open, late.fence = late.fence, open
	if idle, err := d.Idle(); idle || err != nil {
		t.Fatalf("Idle = %v, %v", idle, err)
	}
	if len(d.flying) != 2 || d.flying[0] != late {
		t.Errorf("%d frames in flight, want the late one and the one after it", len(d.flying))
	}
	open, late.fence = late.fence, open
	if idle, err := d.Idle(); !idle || err != nil {
		t.Errorf("Idle = %v, %v later", idle, err)
	}
	b.Reset()
	b.Call(d.dv.DestroyFence, d.dev, open, 0)
	if err := d.run(b, 0); err != nil {
		t.Error(err)
	}
}

// With many frames in flight Ready says that the next should wait. With some
// more NewFrame waits, and gives up after a while, as does a try to free
// memory. Others can use the device meanwhile.
func TestBusy(t *testing.T) {
	d := open(t)
	d.lim.slot = 200 * time.Millisecond
	real, no := d.dv.WaitForFences, fakes(t, d, "fakeTimeout")[0]
	for i := range maxFlying + extra {
		d.dv.WaitForFences = no // no frame finishes
		if ok, err := d.Ready(nil, nil); ok != (i < maxFlying) || err != nil {
			t.Fatalf("Ready = %v, %v with %d frames in flight", ok, err, len(d.flying))
		}
		f := newFrame(t, d)
		d.dv.WaitForFences = real // the software driver waits here
		submit(t, d, f)
	}
	d.dv.WaitForFences = no
	woken := make(chan int, 4)
	for i, caller := range []int{1, 2, 1} { // the third call replaces the first
		if ok, err := d.Ready(caller, func() { woken <- i }); ok || err != nil {
			t.Fatalf("Ready = %v, %v with all frames in flight", ok, err)
		}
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
	alloc := d.dv.AllocateMemory
	d.dv.AllocateMemory = fakes(t, d, "fakeNoMemory")[0]
	start = time.Now()
	_, err = d.NewTexture(device.R8, 5, 5, false)
	if took := time.Since(start); !errors.Is(err, errMemory) || took > 2*time.Second {
		t.Errorf("NewTexture = %v after %v", err, took)
	}
	d.dv.AllocateMemory = alloc
	for sum := 0; sum < 1+2; {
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
	d.dv.WaitForFences = real
	if ok, err := d.Ready(nil, nil); !ok || err != nil {
		t.Errorf("Ready = %v, %v when the frames are done", ok, err)
	}
	d.Drop(newFrame(t, d))
}

// Open has made the pipelines for all that package paint draws, so that no
// frame waits for one.
func TestUsualPipelines(t *testing.T) {
	d := open(t)
	// The software driver compiles a pipeline when it is first drawn with,
	// here all in one frame: over 10 s on a busy machine.
	d.lim.frame, d.lim.batch, d.lim.slot = time.Minute, time.Minute, time.Minute
	before := len(d.pipelines)
	p := paint.New(d, 1<<22)
	defer p.Close()
	c, err := p.NewCanvas(64, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Opaque = true
	if err := c.Begin(); err != nil {
		t.Fatal(err)
	}
	red := gfx.RGBA(200, 0, 0, 128)
	round := new(gfx.Path).Ellipse(32, 32, 20, 20)
	mask := func(lcd bool) *gfx.Mask {
		return &gfx.Mask{Pix: []uint8{40, 90, 200}, Stride: 3, W: 1, H: 1, LCD: lcd}
	}
	for _, clip := range []bool{false, true} {
		for m := gfx.SrcOver; m <= gfx.Luminosity; m++ {
			c.Save()
			if clip {
				c.ClipPath(round)
			}
			c.SetBlendMode(m)
			c.FillRect(gfx.Rect{X: 1, Y: 1, W: 30, H: 30}, red)
			c.SetAlpha(0.5)
			c.Fill(round, red)
			c.SaveLayer(0.5, m)
			c.FillRect(gfx.Rect{X: 2, Y: 2, W: 9, H: 9}, red)
			c.Restore()
			c.Restore()
		}
	}
	c.DrawMask(mask(true), 3, 3, gfx.RGB(1, 2, 3))
	c.DrawMask(mask(false), 5, 5, red)
	c.DrawImage(gfx.NewSurface(4, 4), gfx.Rect{X: 3, Y: 3, W: 20, H: 20})
	c.DrawShadow(round, gfx.Point{X: 2, Y: 2}, 6, red)
	c.BackdropFilter(round, gfx.Filter{gfx.Blur(3)})
	c.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(2)})
	c.Fill(round, red)
	c.Restore()
	c.ClipPath(round)
	c.Clear(red)
	if _, err := c.End(nil); err != nil {
		t.Fatal(err)
	}
	if n := len(d.pipelines); n != before {
		t.Errorf("drawing made %d more pipelines than Open's %d", n-before, before)
	}
	t.Logf("%d pipelines", before)
}

// A lost device ends its helper, so that the driver and the card's memory
// don't wait for Close.
func TestLostEndsHelper(t *testing.T) {
	ended := func(t *testing.T, d *Device) {
		t.Helper()
		if d.Err() == nil {
			t.Fatal("not lost")
		}
		select {
		case <-d.p.Done():
		case <-time.After(5 * time.Second):
			t.Error("the helper still runs")
		}
	}
	t.Run("device lost", func(t *testing.T) {
		d := open(t)
		d.dv.QueueSubmit = fakes(t, d, "fakeDeviceLost")[0]
		d.Submit(newFrame(t, d))
		ended(t, d)
	})
	t.Run("too slow", func(t *testing.T) {
		d := open(t)
		submit(t, d, newFrame(t, d))
		d.dv.WaitForFences = fakes(t, d, "fakeTimeout")[0]
		d.flying[0].sent = time.Now().Add(-time.Hour)
		d.NewFrame()
		ended(t, d)
	})
}

// A device can be lost and closed at once, from several goroutines.
func TestCloseLost(t *testing.T) {
	for range 3 {
		d := open(t)
		var wg sync.WaitGroup
		for _, f := range []func(){
			func() { d.fail(errSlow) }, d.Close, d.Close,
			func() {
				for {
					f, err := d.NewFrame()
					if err != nil {
						return
					}
					d.Submit(f)
				}
			},
		} {
			wg.Add(1)
			go func() { defer wg.Done(); f() }()
		}
		wg.Wait()
		select {
		case <-d.p.Done():
		default:
			t.Error("Close returned before the helper ended")
		}
		if _, err := d.NewFrame(); err == nil {
			t.Error("NewFrame worked")
		}
	}
}

// Lost and closed devices keep no address space, also when frames were in
// use.
func TestLossLeavesNoMemory(t *testing.T) {
	size := func() int {
		b, err := os.ReadFile("/proc/self/status")
		if err != nil {
			t.Fatal(err)
		}
		_, v, _ := strings.Cut(string(b), "VmSize:")
		var kb int
		if _, err := fmt.Sscan(v, &kb); err != nil {
			t.Fatal(err)
		}
		return kb >> 10 // MiB
	}
	round := func(end func(d *Device, f *device.Frame)) {
		d := open(t)
		x := texture2(t, d, device.BGRA8, 64, 64, true)
		draw := func() *device.Frame {
			f := newFrame(t, d)
			f.Upload(x, whole(x), true)
			return f
		}
		submit(t, d, draw())
		f, g := draw(), draw()
		submit(t, d, f)
		end(d, g)
		d.Close()
	}
	ends := []func(d *Device, f *device.Frame){
		func(d *Device, f *device.Frame) { d.fail(errSlow); d.Drop(f) },
		func(d *Device, f *device.Frame) { d.fail(errSlow); d.Submit(f) },
		func(d *Device, f *device.Frame) { d.Close(); d.Drop(f) },
		func(d *Device, f *device.Frame) { d.Drop(f) },
	}
	round(ends[0])
	before := size()
	for _, end := range ends {
		round(end)
	}
	if n := size() - before; n > 512 {
		t.Errorf("%d devices left %d MiB of address space behind", len(ends), n)
	}
}
