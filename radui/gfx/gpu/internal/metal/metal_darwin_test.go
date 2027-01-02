//go:build arm64

package metal

import (
	"bytes"
	"errors"
	"image"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/mach"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

func open(t testing.TB) *Device {
	t.Helper()
	o := Options{}
	if need != "need" {
		o.Name = need
	}
	d, err := Open(o)
	if err != nil {
		missing(t, err)
	}
	t.Cleanup(d.Close)
	return d
}

func texture2(t testing.TB, d *Device, f device.Format, w, h int, target bool) device.Texture {
	t.Helper()
	x, err := d.NewTexture(f, w, h, target)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func newFrame(t testing.TB, d *Device) *device.Frame {
	t.Helper()
	f, err := d.NewFrame()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func submit(t testing.TB, d *Device, f *device.Frame) device.Ticket {
	t.Helper()
	k, err := d.Submit(f)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func read(t testing.TB, d *Device, x device.Texture) *gfx.Surface {
	t.Helper()
	s := gfx.NewSurface(x.Size().X, x.Size().Y)
	if err := d.Read(x, image.Rectangle{Max: x.Size()}, s.Pix, s.Stride); err != nil {
		t.Fatal(err)
	}
	return s
}

func same(t testing.TB, got, want *gfx.Surface, limit int) {
	t.Helper()
	worst, at := 0, 0
	for i := range want.Pix {
		if d := int(got.Pix[i]) - int(want.Pix[i]); max(d, -d) > worst {
			worst, at = max(d, -d), i
		}
	}
	if worst > limit {
		t.Errorf("off by %d at (%d,%d): %v, want %v", worst, at%want.Stride/4, at/want.Stride,
			got.Pix[at&^3:at&^3+4], want.Pix[at&^3:at&^3+4])
	}
}

func whole(x device.Texture) image.Rectangle { return image.Rectangle{Max: x.Size()} }

func color(c gfx.Color) uint32 {
	m := func(v uint8) uint32 { return (uint32(v)*uint32(c.A) + 127) / 255 }
	return m(c.B) | m(c.G)<<8 | m(c.R)<<16 | uint32(c.A)<<24
}

// Random rectangles over each other, some with coverage, look as the CPU
// draws them.
func TestFill(t *testing.T) {
	d := open(t)
	t.Logf("%+v", d.Info())
	const w, h = 300, 200
	target := texture2(t, d, device.BGRA8, w, h, true)
	atlas := texture2(t, d, device.R8, 128, 128, false)
	rnd := rand.New(rand.NewPCG(1, 2))
	mask := &gfx.Mask{Pix: make([]uint8, 128*128), Stride: 128, W: 128, H: 128}
	for i := range mask.Pix {
		mask.Pix[i] = uint8(rnd.Uint32())
	}
	f := newFrame(t, d)
	up := f.Upload(atlas, whole(atlas), true)
	for y := range 128 {
		copy(up[y*128:], mask.Pix[y*mask.Stride:][:128])
	}
	want := gfx.NewSurface(w, h)
	want.Clear(gfx.RGB(200, 210, 220))
	p := f.Pass(target, device.Clear, [4]float32{200. / 255, 210. / 255, 220. / 255, 1})
	var list []device.Instance
	for range 40 {
		x, y, dx, dy := rnd.IntN(w+40)-20, rnd.IntN(h+40)-20, 1+rnd.IntN(100), 1+rnd.IntN(100)
		c := gfx.RGBA(uint8(rnd.Uint32()), uint8(rnd.Uint32()), uint8(rnd.Uint32()), uint8(rnd.Uint32()))
		q := device.Instance{X0: int16(x), Y0: int16(y), X1: int16(x + dx), Y1: int16(y + dy), Paint: color(c)}
		if rnd.IntN(2) == 0 {
			u, v := rnd.IntN(28), rnd.IntN(28)
			q.Coverage, q.Flags = device.At(u, v), device.AtlasCoverage
			m := &gfx.Mask{Pix: make([]uint8, dx*dy), Stride: dx, W: dx, H: dy}
			for r := range dy {
				copy(m.Pix[r*m.Stride:][:dx], mask.Pix[(v+r)*mask.Stride+u:])
			}
			want.DrawMask(m, x, y, c)
		} else {
			want.FillRect(gfx.Rect{X: float64(x), Y: float64(y), W: float64(dx), H: float64(dy)}, c)
		}
		list = append(list, q)
	}
	first := device.Add(&f.Instances, list...)
	p.Draws = append(p.Draws, device.Draw{
		Shader: device.Paint, Blend: device.Over, Textures: [device.Slots]device.Texture{atlas},
		Clip: whole(target), First: first, Count: len(list),
	})
	submit(t, d, f)
	same(t, read(t, d, target), want, 2)
}

func fill(f *device.Frame, p *device.Pass, r, clip image.Rectangle, c gfx.Color, b device.Blend) {
	i := device.Add(&f.Instances, device.Instance{
		X0: int16(r.Min.X), Y0: int16(r.Min.Y), X1: int16(r.Max.X), Y1: int16(r.Max.Y), Paint: color(c),
	})
	p.Draws = append(p.Draws, device.Draw{Shader: device.Paint, Blend: b, Clip: clip, First: i, Count: 1})
}

func fillCPU(s *gfx.Surface, r image.Rectangle, c gfx.Color) {
	s.FillRect(gfx.Rect{X: float64(r.Min.X), Y: float64(r.Min.Y), W: float64(r.Dx()), H: float64(r.Dy())}, c)
}

// Operations happen in order, over several passes and frames, clips hold,
// and copies reach the right pixels, also inside one texture.
func TestOrder(t *testing.T) {
	d := open(t)
	a, b := texture2(t, d, device.BGRA8, 64, 64, true), texture2(t, d, device.BGRA8, 64, 64, true)
	red, green, blue := gfx.RGB(255, 0, 0), gfx.RGB(0, 255, 0), gfx.RGBA(0, 0, 255, 128)
	wa, wb := gfx.NewSurface(64, 64), gfx.NewSurface(64, 64)

	f := newFrame(t, d)
	p := f.Pass(a, device.Clear, [4]float32{0, 0, 0, 1})
	fill(f, p, image.Rect(0, 0, 40, 40), image.Rect(10, 10, 64, 64), red, device.Over)
	f.Copy(b, image.Pt(0, 0), a, whole(a))
	p = f.Pass(a, device.Keep, [4]float32{})
	fill(f, p, image.Rect(20, 20, 60, 60), whole(a), blue, device.Over)
	fill(f, p, image.Rect(50, 0, 64, 10), whole(a), green, device.Replace)
	submit(t, d, f)

	f = newFrame(t, d)
	f.Copy(b, image.Pt(5, 40), a, image.Rect(15, 15, 35, 30))
	f.Copy(b, image.Pt(40, 0), b, image.Rect(10, 10, 30, 30))
	up := f.Upload(b, image.Rect(0, 0, 4, 3), false)
	for i := range up {
		up[i] = uint8(255 - i)
	}
	p = f.Pass(b, device.Keep, [4]float32{})
	fill(f, p, image.Rect(1, 1, 3, 2), whole(b), green, device.Over)
	submit(t, d, f)

	wa.Clear(gfx.RGB(0, 0, 0))
	fillCPU(wa, image.Rect(10, 10, 40, 40), red)
	wb.CopyFrom(wa, 0, 0, 64, 64, 0, 0)
	fillCPU(wa, image.Rect(20, 20, 60, 60), blue)
	fillCPU(wa, image.Rect(50, 0, 64, 10), green)
	wb.CopyFrom(wa, 15, 15, 20, 15, 5, 40)
	wb.CopyFrom(wb, 10, 10, 20, 20, 40, 0)
	for i := range 48 {
		wb.Pix[i/16*wb.Stride+i%16] = uint8(255 - i)
	}
	fillCPU(wb, image.Rect(1, 1, 3, 2), green)
	same(t, read(t, d, a), wa, 1)
	same(t, read(t, d, b), wb, 1)

	part := make([]byte, 5*100)
	if err := d.Read(b, image.Rect(40, 5, 60, 10), part, 100); err != nil {
		t.Fatal(err)
	}
	for y := range 5 {
		if !bytes.Equal(part[y*100:][:80], wb.Pix[(5+y)*wb.Stride+160:][:80]) {
			t.Errorf("row %d of the part differs", y)
		}
	}
}

// Every blend makes a pipeline and does what its factors say.
func TestBlends(t *testing.T) {
	d := open(t)
	x := texture2(t, d, device.BGRA8, 8, 8, true)
	s, dst := [4]float64{0.2, 0.3, 0.4, 0.5}, [4]float64{0.5, 0.25, 0.1, 0.8} // b g r a, premultiplied
	factor := func(k device.Factor) float64 {
		return [...]float64{0, 1, s[3], 1 - s[3], dst[3], 1 - dst[3]}[k]
	}
	// The last one needs a shader with a second output, which package paint
	// tests.
	for i := range device.OneMinusSrc1Color {
		for j := range device.OneMinusSrc1Color {
			f := newFrame(t, d)
			p := f.Pass(x, device.Clear, [4]float32{float32(dst[2]), float32(dst[1]), float32(dst[0]), float32(dst[3])})
			var c uint32
			for k, v := range s {
				c |= uint32(v*255+0.5) << (8 * k)
			}
			n := device.Add(&f.Instances, device.Instance{X1: 8, Y1: 8, Paint: c})
			p.Draws = append(p.Draws, device.Draw{Blend: device.Blend{Src: i, Dst: j}, Clip: whole(x), First: n, Count: 1})
			submit(t, d, f)
			got := read(t, d, x).Pix[:4]
			for k := range 4 {
				want := min(1, s[k]*factor(i)+dst[k]*factor(j)) * 255
				if e := float64(got[k]) - want; e > 2 || e < -2 {
					t.Errorf("blend %d %d, channel %d: %d, want %.1f", i, j, k, got[k], want)
				}
			}
		}
	}
}

// Frames and textures come and go while the card is still busy with
// others, from several goroutines, and nothing piles up.
func TestManyFrames(t *testing.T) {
	d := open(t)
	n := 60
	if testing.Short() {
		n = 15
	}
	var wg sync.WaitGroup
	for g := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			target, err := d.NewTexture(device.BGRA8, 200, 100, true)
			if err != nil {
				t.Error(err)
				return
			}
			c := gfx.RGB(uint8(40*g), 100, 50)
			for i := range n {
				img, err := d.NewTexture(device.BGRA8, 50, 50, false)
				if err != nil {
					t.Error(err)
					return
				}
				f, err := d.NewFrame()
				if err != nil {
					t.Error(err)
					return
				}
				up := f.Upload(img, whole(img), true)
				for k := range up {
					up[k] = uint8(i)
				}
				p := f.Pass(target, device.Clear, [4]float32{0, 0, 0, 1})
				for x := range 2000 + i*50 {
					fill(f, p, image.Rect(x%200, 0, x%200+1, 100), whole(target), c, device.Over)
				}
				f.Copy(target, image.Pt(10, 10), img, whole(img))
				if i%7 == 3 && i != n-1 {
					d.Drop(f)
				} else if k, err := d.Submit(f); err != nil {
					t.Error(err)
					return
				} else if i%5 == 0 && !k.Wait(20*time.Second) {
					t.Error("a frame took too long")
				}
				img.Free()
				img.Free()
			}
			s := gfx.NewSurface(200, 100)
			if err := d.Read(target, whole(target), s.Pix, s.Stride); err != nil {
				t.Error(err)
				return
			}
			if got := s.Pixel(5, 5); got != c {
				t.Errorf("%v, want %v", got, c)
			}
			if got := s.Pix[20*s.Stride+4*20]; int(got) != n-1 {
				t.Errorf("the copied picture has %d, want %d", got, n-1)
			}
		}()
	}
	wg.Wait()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.free)+len(d.flying) > maxFlying+extra+3 {
		t.Errorf("%d free frames, %d in flight", len(d.free), len(d.flying))
	}
}

// A frame that was large once gives its memory back.
func TestShrink(t *testing.T) {
	d := open(t)
	f := newFrame(t, d)
	f.Texels.Append(20 << 20)
	d.Drop(f)
	large := f
	for i := range 210 {
		f := newFrame(t, d)
		if f != large {
			t.Fatal("not the same frame again")
		}
		if n := f.Texels.Cap(); (n >= 20<<20) != (i <= 101) && i != 101 {
			t.Fatalf("%d bytes after %d small frames", n, i)
		}
		submit(t, d, f).Wait(10 * time.Second)
	}
}

// Several large frames under way at once, as of a window that plays a large
// film, and then one at a time: all of them give their memory back, not only
// the one that is used again.
func TestShrinkResting(t *testing.T) {
	d := open(t)
	var large []*device.Frame
	for range 3 {
		f := newFrame(t, d)
		f.Texels.Append(33 << 20)
		large = append(large, f)
	}
	for _, f := range large {
		submit(t, d, f)
	}
	for range 200 {
		submit(t, d, newFrame(t, d)).Wait(10 * time.Second)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	held := 0
	for _, f := range slices.Concat(d.free, d.flying) {
		held += f.held()
	}
	if held > 4<<20 {
		t.Errorf("%d MB are still held after 200 small frames", held>>20)
	}
}

// A frame with a mistake is refused, and the device goes on.
func TestMistakes(t *testing.T) {
	d, e := open(t), open(t)
	x, s := texture2(t, d, device.BGRA8, 10, 10, true), texture2(t, d, device.R8, 10, 10, false)
	other, freed := texture2(t, e, device.BGRA8, 10, 10, true), texture2(t, d, device.BGRA8, 10, 10, true)
	freed.Free()
	big := image.Rect(0, 0, 11, 10)
	quad := func(f *device.Frame, w device.Draw) {
		w.First, w.Count, w.Clip = device.Add(&f.Instances, device.Instance{X1: 9, Y1: 9}), 1, whole(x)
		p := f.Pass(x, device.Keep, [4]float32{})
		p.Draws = append(p.Draws, w)
	}
	draw := func(f *device.Frame, first, count int) {
		quad(f, device.Draw{})
		w := &f.Ops[0].Pass.Draws[0]
		w.First, w.Count = first, count
	}
	const missing, area, count, unknown = "missing, freed or another", " to ", "a draw of", "unknown shader or blend"
	for _, c := range []struct {
		name, want string
		make       func(f *device.Frame)
	}{
		{"other device", missing, func(f *device.Frame) { f.Pass(other, device.Keep, [4]float32{}) }},
		{"freed", missing, func(f *device.Frame) { f.Pass(freed, device.Keep, [4]float32{}) }},
		{"freed picture", missing, func(f *device.Frame) { quad(f, device.Draw{Textures: [device.Slots]device.Texture{freed}}) }},
		{"nil target", missing, func(f *device.Frame) { f.Pass(nil, device.Keep, [4]float32{}) }},
		{"nil upload", missing, func(f *device.Frame) { f.Ops = append(f.Ops, device.Op{}) }},
		{"no target", "no target", func(f *device.Frame) { f.Pass(s, device.Keep, [4]float32{}) }},
		{"load", "wrong Load", func(f *device.Frame) { f.Pass(x, device.Discard+1, [4]float32{}) }},
		{"large upload", area, func(f *device.Frame) { f.Upload(x, big, false) }},
		{"early upload", area, func(f *device.Frame) { f.Upload(x, big, true) }},
		{"offset", area, func(f *device.Frame) { f.Upload(x, whole(x), false); f.Ops[0].Upload.Offset = 4 }},
		{"odd offset", area, func(f *device.Frame) { f.Texels.Append(1000); f.Upload(x, whole(x), false); f.Ops[0].Upload.Offset = 1 }},
		{"huge offset", area, func(f *device.Frame) { f.Upload(x, whole(x), false); f.Ops[0].Upload.Offset = math.MaxInt &^ 3 }},
		{"large copy", area, func(f *device.Frame) { f.Copy(x, image.Pt(1, 0), x, whole(x)) }},
		{"formats", area, func(f *device.Frame) { f.Copy(x, image.Pt(0, 0), s, whole(s)) }},
		{"overlap", area, func(f *device.Frame) { f.Copy(x, image.Pt(1, 1), x, image.Rect(0, 0, 5, 5)) }},
		{"negative", count, func(f *device.Frame) { draw(f, -1, 1) }},
		{"too many", count, func(f *device.Frame) { draw(f, 0, 2) }},
		{"huge", count, func(f *device.Frame) { draw(f, math.MaxInt, 1) }},
		{"huge count", count, func(f *device.Frame) { draw(f, 1, math.MaxInt) }},
		{"shader", unknown, func(f *device.Frame) { quad(f, device.Draw{Shader: device.NumShaders}) }},
		{"blend", unknown, func(f *device.Frame) { quad(f, device.Draw{Blend: device.Blend{Src: device.NumFactors}}) }},
		{"reads itself", "its own target", func(f *device.Frame) { quad(f, device.Draw{Textures: [device.Slots]device.Texture{x}}) }},
	} {
		f := newFrame(t, d)
		c.make(f)
		if _, err := d.Submit(f); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if err := d.Err(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
	f := newFrame(t, d)
	f.Instances.Append(maxStream + 4)
	if _, err := d.Submit(f); err == nil || !strings.Contains(err.Error(), "the card takes") {
		t.Errorf("too many instances: %v", err)
	}
	foreign, twice := newFrame(t, e), newFrame(t, d)
	if _, err := d.Submit(foreign); err == nil {
		t.Error("submitted another device's frame")
	}
	d.Drop(foreign)
	submit(t, d, twice)
	if _, err := d.Submit(twice); err == nil {
		t.Error("submitted a frame twice")
	}
	a := newFrame(t, d)
	d.Drop(a)
	d.Drop(a)
	if a, b := newFrame(t, d), newFrame(t, d); a == b {
		t.Error("two callers have one frame")
	}
	for _, size := range []image.Point{{0, 1}, {1, -1}, {1 << 30, 1}} {
		if _, err := d.NewTexture(device.R8, size.X, size.Y, false); err == nil {
			t.Errorf("a texture of %v", size)
		}
	}
	if err := d.Read(x, big, make([]byte, 1000), 44); err == nil {
		t.Error("read too much")
	}
	if err := d.Read(x, whole(x), make([]byte, 100), 40); err == nil {
		t.Error("read into too little")
	}
	f = newFrame(t, d)
	fill(f, f.Pass(x, device.Discard, [4]float32{}), whole(x), whole(x), gfx.RGB(1, 2, 3), device.Replace)
	submit(t, d, f)
	if got := read(t, d, x).Pixel(9, 9); got != gfx.RGB(1, 2, 3) {
		t.Errorf("after the mistakes: %v", got)
	}
}

// stuck puts n frames in flight that never finish.
func stuck(t *testing.T, d *Device, n int) (list []*ticket) {
	t.Helper()
	for range n {
		f := newFrame(t, d)
		d.mu.Lock()
		k := &ticket{d: d, value: 1, event: d.card.Send("newSharedEvent")}
		pooled(func() { k.buffer = d.queue.Send("commandBuffer").Retain() })
		x := f.Private.(*frame)
		x.taken, x.ticket, x.sent = false, k, time.Now()
		d.flying = append(d.flying, x)
		d.mu.Unlock()
		list = append(list, k)
	}
	return list
}

// With many frames in flight Ready says that the next should wait. With some
// more NewFrame waits, and gives up after a while. Others can use the device
// meanwhile.
func TestBusy(t *testing.T) {
	d := open(t)
	d.lim.slot = 200 * time.Millisecond
	var list []*ticket
	for i := range maxFlying + extra {
		if ok, err := d.Ready(nil, nil); ok != (i < maxFlying) || err != nil {
			t.Fatalf("Ready = %v, %v with %d frames in flight", ok, err, len(d.flying))
		}
		d.Drop(newFrame(t, d))
		list = append(list, stuck(t, d, 1)...)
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
	d.mu.Lock()
	d.drawStatus = func(objc.ID) uint64 { return statusCompleted }
	d.mu.Unlock()
	if ok, err := d.Ready(nil, nil); !ok || err != nil {
		t.Errorf("Ready = %v, %v when the frames are done", ok, err)
	}
	if ok, err := d.Drawn(list[1], 1, nil); !ok || err != nil {
		t.Errorf("Drawn = %v, %v when the frames are done", ok, err)
	}
	if len(d.wakers) > 0 || len(d.flying) > 0 {
		t.Errorf("%d wakers and %d frames are left", len(d.wakers), len(d.flying))
	}
	submit(t, d, newFrame(t, d))
}

// A card that never finishes a frame is a lost one.
func TestSlow(t *testing.T) {
	d := open(t)
	k := stuck(t, d, 1)[0]
	d.Drop(newFrame(t, d))
	d.lim.frame = time.Millisecond
	time.Sleep(5 * time.Millisecond)
	if _, err := d.Drawn(k, nil, nil); err == nil || !strings.Contains(err.Error(), "didn't draw") || d.Err() == nil {
		t.Errorf("Drawn = %v, Err = %v", err, d.Err())
	}
}

// When the card is gone everything returns an error, and nobody waits for
// it any more.
func TestLost(t *testing.T) {
	d := open(t)
	x := texture2(t, d, device.BGRA8, 10, 10, true)
	pending := newFrame(t, d)
	pending.Pass(x, device.Discard, [4]float32{})
	list := stuck(t, d, maxFlying)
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
	if err := d.Read(x, whole(x), make([]byte, 400), 40); err == nil {
		t.Error("Read worked")
	}
	if ok, err := d.Ready(nil, nil); ok || err == nil || !strings.Contains(err.Error(), "the test took it") {
		t.Errorf("Ready = %v, %v", ok, err)
	}
	d.Drop(pending)
	d.Close()
	d.Close()
	x.Free()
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
					fill(f, f.Pass(x, device.Discard, [4]float32{}), whole(x), whole(x), gfx.RGB(1, 2, 3), device.Over)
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

func TestOpen(t *testing.T) {
	open(t)
	if _, err := Open(Options{Name: "no such card"}); err == nil || !strings.Contains(err.Error(), "no such card") {
		t.Errorf("Open = %v", err)
	}
}

// A frame that the card gives up makes the device lost, also when a later
// one has raised the event over its number.
func TestGivenUp(t *testing.T) {
	for _, later := range []bool{false, true} {
		d := open(t)
		d.drawStatus = func(objc.ID) uint64 { return statusError }
		k := stuck(t, d, 1)[0]
		if later {
			k.event.Send("setSignaledValue:", 2)
		}
		if !k.Wait(time.Second) {
			t.Error("the frame isn't done")
		}
		if _, err := d.NewFrame(); err == nil || !strings.Contains(err.Error(), "gave a frame up") {
			t.Errorf("a later frame is done %v: NewFrame = %v", later, err)
		}
	}
}

// A frame can have several command buffers, and each says only how it went
// itself. One that the card gives up makes the device lost, wherever it is.
func TestGivenUpInside(t *testing.T) {
	for bad := range 3 {
		d := open(t)
		f := newFrame(t, d).Private.(*frame)
		d.mu.Lock()
		err := d.submit(f, func(r *recorder) {
			for range 2 {
				if err := r.split(); err != nil {
					t.Error(err)
				}
			}
		})
		d.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		k := f.ticket
		all := append(slices.Clone(k.before), k.buffer)
		if len(all) != 3 {
			t.Fatalf("%d command buffers", len(all))
		}
		var status atomic.Uint64
		d.mu.Lock()
		d.drawStatus = func(b objc.ID) uint64 {
			if b == all[bad] {
				return status.Load()
			}
			return statusCompleted
		}
		d.mu.Unlock()
		if k.Wait(5 * time.Millisecond) {
			t.Errorf("done without the status of buffer %d", bad)
		}
		status.Store(statusError)
		if !k.Wait(5 * time.Second) {
			t.Error("the frame isn't done")
		}
		if _, err := d.NewFrame(); err == nil || !strings.Contains(err.Error(), "gave a frame up") {
			t.Errorf("buffer %d is given up: NewFrame = %v", bad, err)
		}
	}
}

// slowDriver has the driver take no frame over until the function is called.
func slowDriver(d *Device) (release func()) {
	gate := make(chan struct{})
	var has atomic.Bool
	d.mu.Lock()
	defer d.mu.Unlock()
	d.drawStatus = func(objc.ID) uint64 {
		if has.Load() {
			return statusScheduled
		}
		return statusScheduled - 1
	}
	d.schedule = func(objc.ID) { <-gate }
	return sync.OnceFunc(func() { has.Store(true); close(gate) })
}

// A driver that doesn't take a frame over holds the window up once, for a
// moment.
func TestDriverBusy(t *testing.T) {
	d := open(t)
	release := slowDriver(d)
	defer release()
	d.lim.scheduled = 200 * time.Millisecond
	list := stuck(t, d, 2)
	start := time.Now()
	if err := d.Scheduled(list[0]); !errors.Is(err, device.ErrBusy) {
		t.Fatalf("Scheduled = %v", err)
	}
	if took := time.Since(start); took < d.lim.scheduled || took > 2*time.Second {
		t.Errorf("a wait of %v", took)
	}
	d.lim.scheduled = time.Minute
	start = time.Now()
	for _, k := range list {
		if err := d.Scheduled(k); !errors.Is(err, device.ErrBusy) {
			t.Errorf("Scheduled = %v", err)
		}
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("another wait of %v", took)
	}
	release()
	for end := time.Now().Add(5 * time.Second); d.stuck.Load() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("still stuck")
		}
	}
	for _, k := range list {
		if err := d.Scheduled(k); err != nil {
			t.Errorf("Scheduled = %v when the driver has the frame", err)
		}
	}
}

// Metal itself takes no frame over while the one before it waits for
// something that doesn't come.
func TestDriverBlocked(t *testing.T) {
	d := open(t)
	d.lim.scheduled, d.lim.taken = 200*time.Millisecond, time.Second
	gate := d.card.Send("newSharedEvent")
	defer gate.Release()
	pooled(func() {
		b := d.queue.Send("commandBuffer")
		b.Send("encodeWaitForEvent:value:", gate, uint64(1))
		b.Send("commit")
	})
	defer gate.Send("setSignaledValue:", uint64(1)) // also lets go of the goroutine
	k := submit(t, d, newFrame(t, d))
	start := time.Now()
	if err := d.Scheduled(k); !errors.Is(err, device.ErrBusy) {
		t.Errorf("Scheduled = %v", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("a wait of %v", took)
	}
	time.Sleep(d.lim.taken)
	if _, err := d.Idle(); err == nil || !strings.Contains(err.Error(), "take a frame over") {
		t.Errorf("Idle = %v", err)
	}
}

// Nobody waits for the driver of a device that is lost.
func TestDriverBusyLost(t *testing.T) {
	d := open(t)
	defer slowDriver(d)()
	d.lim.scheduled = time.Minute
	k := stuck(t, d, 1)[0]
	time.AfterFunc(50*time.Millisecond, func() { d.Lose(errors.New("the test took it")) })
	start := time.Now()
	if err := d.Scheduled(k); err == nil || !strings.Contains(err.Error(), "the test took it") {
		t.Errorf("Scheduled = %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("found out after %v", took)
	}
}

// A driver that never takes a frame over is given up before a card that
// takes long to draw one.
func TestDriverHangs(t *testing.T) {
	d := open(t)
	release := slowDriver(d)
	defer release()
	d.lim.taken = time.Millisecond
	k := stuck(t, d, 1)[0]
	time.Sleep(5 * time.Millisecond)
	if _, err := d.Drawn(k, nil, nil); err == nil || !strings.Contains(err.Error(), "take a frame over") {
		t.Errorf("Drawn = %v", err)
	}
	d = open(t)
	slowDriver(d)() // it has the frame, and the card is slow
	d.lim.taken = time.Millisecond
	k = stuck(t, d, 1)[0]
	time.Sleep(5 * time.Millisecond)
	if ok, err := d.Drawn(k, nil, nil); ok || err != nil {
		t.Errorf("Drawn = %v, %v", ok, err)
	}
}

// The event can come before the command buffer's status. Until that says how
// the frame went, it isn't done.
func TestStatusLags(t *testing.T) {
	d := open(t)
	var status atomic.Uint64
	d.drawStatus = func(objc.ID) uint64 { return status.Load() }
	k := stuck(t, d, 1)[0]
	k.event.Send("setSignaledValue:", 1)
	if k.Wait(5 * time.Millisecond) {
		t.Error("done without a status")
	}
	time.AfterFunc(20*time.Millisecond, func() { status.Store(statusCompleted) })
	if !k.Wait(5*time.Second) || k.failed() != nil {
		t.Errorf("not done: %v", k.failed())
	}
	if ok, err := d.Drawn(k, nil, nil); !ok || err != nil {
		t.Errorf("Drawn = %v, %v", ok, err)
	}
}

// A picture that is copied to an IOSurface arrives there.
func TestShared(t *testing.T) {
	t.Run("bytes", func(t *testing.T) { testShared(t, device.BGRA8, darwin.NewSurface) })
	t.Run("floats", func(t *testing.T) { testShared(t, device.RGBA16F, darwin.NewWideSurface) })
}

func testShared(t *testing.T, format device.Format, create func(w, h int) (*darwin.Surface, error)) {
	d := open(t)
	if err := d.Prepare(format); err != nil {
		t.Error(err)
	}
	if err := darwin.Load(); err != nil {
		t.Fatal(err)
	}
	const w, h = 301, 77
	s, err := create(w, h)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Release()
	shared, err := d.NewShared(format, s.Ref, w, h)
	if err != nil {
		t.Fatal(err)
	}
	defer shared.Free()
	x := texture2(t, d, format, w, h, true)
	f := newFrame(t, d)
	up := f.Upload(x, whole(x), false)
	rnd := rand.New(rand.NewPCG(3, 4))
	for i := range up {
		up[i] = uint8(rnd.Uint32())
	}
	want := bytes.Clone(up)
	f.Copy(shared, image.Point{}, x, whole(x))
	k := submit(t, d, f)
	if err := d.Taken(k, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if !k.Wait(10 * time.Second) {
		t.Fatal("the frame isn't done")
	}
	if err := d.Scheduled(k); err != nil { // does nothing now
		t.Fatal(err)
	}
	pix, err := s.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Unlock()
	n := format.Size()
	for y := range h {
		if !bytes.Equal(pix[y*s.Stride:][:n*w], want[y*n*w:][:n*w]) {
			t.Fatalf("row %d differs", y)
		}
	}
}

// Frames that read memory of the caller's look as they should, also when the
// memory changes or goes away between them, and so do frames with their own
// memory in between.
func TestImport(t *testing.T) {
	d := open(t)
	const w, h = 64, 40
	x := texture2(t, d, device.BGRA8, w, h, true)
	var shared *mach.Memory
	for i := range 40 {
		c := gfx.RGB(uint8(6*i), 100, 200)
		// What a frame of the usual kind holds goes into shared memory.
		plain := newFrame(t, d)
		fill(plain, plain.Pass(x, device.Discard, [4]float32{}), whole(x), whole(x), c, device.Replace)
		if i%3 == 2 {
			submit(t, d, plain)
		} else {
			if shared != nil && i%2 == 0 {
				d.Forget(shared.Bytes())
				shared.Close() // and the next has the same address, as a rule
				shared = nil
			}
			if shared == nil {
				var err error
				if shared, err = mach.NewMemory(plain.Instances.Len()); err != nil {
					t.Fatal(err)
				}
			}
			n := copy(shared.Bytes(), plain.Instances.Bytes())
			f := newFrame(t, d)
			if err := d.Import(f, 0, shared.Bytes(), n); err != nil {
				t.Fatal(err)
			}
			if f.Instances.Len() != n {
				t.Fatalf("the stream has %d bytes of %d", f.Instances.Len(), n)
			}
			p := f.Pass(x, device.Discard, [4]float32{})
			p.Draws = append(p.Draws, plain.Ops[0].Pass.Draws...)
			d.Drop(plain)
			submit(t, d, f)
		}
		want := gfx.NewSurface(w, h)
		fillCPU(want, whole(x), c)
		same(t, read(t, d, x), want, 0) // and the frame is drawn
	}
	if len(d.imports) != 1 {
		t.Errorf("%d memories in mind, want 1", len(d.imports))
	}
	defer shared.Close()
	defer d.Close()

	f, dropped := newFrame(t, d), newFrame(t, d)
	d.Drop(dropped)
	mem := shared.Bytes()
	for name, err := range map[string]error{
		"a dropped frame":  d.Import(dropped, 0, mem, 1),
		"no such stream":   d.Import(f, 3, mem, 1),
		"more than all":    d.Import(f, 0, mem, len(mem)+1),
		"a part of a page": d.Import(f, 0, mem[1:], 1),
		"no memory":        d.Import(f, 0, nil, 1),
	} {
		if err == nil {
			t.Errorf("Import succeeds: %s", name)
		}
	}
	if err := d.Import(f, 0, nil, 0); err != nil {
		t.Errorf("Import of nothing: %v", err)
	}
	d.Drop(f)
}

// All streams can be the caller's memory, uploads too, and what a frame adds
// to such a stream goes into memory of its own.
func TestImportGrows(t *testing.T) {
	d := open(t)
	shared, err := mach.NewMemory(1)
	if err != nil {
		t.Fatal(err)
	}
	defer shared.Close()
	defer d.Close()
	side := 1
	for side*side*4 <= len(shared.Bytes()) {
		side++
	}
	x := texture2(t, d, device.BGRA8, side, side, true)
	f := newFrame(t, d)
	for i := range shared.Bytes() {
		shared.Bytes()[i] = 50
	}
	if err := d.Import(f, 2, shared.Bytes(), 4); err != nil {
		t.Fatal(err)
	}
	f.Texels.Set(shared.Bytes(), 0) // the first upload fits
	if up := f.Upload(x, image.Rect(0, 0, side, 1), false); up[0] != 50 {
		t.Error("the upload isn't in the shared memory")
	}
	up := f.Upload(x, image.Rect(0, 1, side, side), false)
	for i := range up {
		up[i] = 200
	}
	submit(t, d, f)
	got := read(t, d, x)
	for y := range side {
		want := byte(200)
		if y == 0 {
			want = 50
		}
		if row := got.Pix[y*got.Stride:][:4*side]; !bytes.Equal(row, bytes.Repeat([]byte{want}, 4*side)) {
			t.Fatalf("row %d is wrong", y)
		}
	}
}
