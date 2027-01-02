//go:build linux && (amd64 || arm64)

package vulkan

import (
	"bytes"
	"errors"
	"flag"
	"image"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// With RADUI_GPU_TEST=need nothing that a test uses may be missing: a
// driver, the validation layer, Vulkan's headers, a C compiler and
// glslangValidator. Another value is a part of the name of the card to use.
var need = os.Getenv("RADUI_GPU_TEST")

func missing(t testing.TB, what any) {
	t.Helper()
	if need == "need" {
		t.Fatal(what)
	}
	t.Skip(what)
}

// falseAlarm reports whether a message of the validation layer is that an image
// in a layout from outside can't be used for what it is used for. The layer
// takes what the software driver can do with such a layout for nothing. It is
// in the driver's list, where canBorrow and findLayouts look for it.
func falseAlarm(s string) bool {
	if !strings.Contains(s, "VK_IMAGE_TILING_DRM_FORMAT_MODIFIER_EXT") {
		return false
	}
	for _, id := range []string{"VkImageViewCreateInfo-None-02273", "vkCmdCopyImage-dstImage-01996", "vkCmdCopyImageToBuffer-srcImage-01998"} {
		if strings.Contains(s, id) {
			return true
		}
	}
	return false
}

// open opens the best card, or the software driver. Messages from the
// validation layer, which is on where it is installed, are errors.
func open(t testing.TB) *Device {
	t.Helper()
	if tt, ok := t.(*testing.T); ok {
		if b, err := os.ReadFile("/usr/share/vulkan/explicit_layer.d/VkLayer_khronos_validation.json"); err == nil {
			tt.Setenv("VK_INSTANCE_LAYERS", "VK_LAYER_KHRONOS_validation")
			if bytes.Contains(b, []byte(`"api_version": "1.3`)) {
				tt.Setenv("VK_LAYER_ENABLES", "VK_VALIDATION_FEATURE_ENABLE_SYNCHRONIZATION_VALIDATION_EXT")
			} else {
				tt.Setenv("VK_LAYER_VALIDATE_SYNC", "1") // newer ones complain about the other name
			}
		} else if need == "need" {
			t.Fatal("no validation layer")
		}
	}
	o := Options{Software: true}
	if need != "need" {
		o.Name = need
	}
	var mu sync.Mutex
	var log []string
	o.Log = func(s string) { mu.Lock(); log = append(log, s); mu.Unlock() }
	d, err := Open(o)
	if err != nil {
		if need != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	t.Cleanup(func() {
		d.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, s := range log {
			if falseAlarm(s) {
				continue
			}
			if strings.Contains(s, "VUID") || strings.Contains(s, "Validation") {
				t.Error(s)
			}
		}
	})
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

// fakes returns the functions of testdata/syncfd.c.
func fakes(t *testing.T, d *Device, names ...string) []chelper.Func {
	t.Helper()
	cc, include := compiler(t)
	file := filepath.Join(t.TempDir(), "libsyncfd.so")
	if out, err := exec.Command(cc, "-shared", "-fPIC", "-Wall", "-Wno-unused-parameter", "-I", include, "-o", file, "testdata/syncfd.c", "-ldl", "-lpthread").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	lib, err := d.p.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := lib.Funcs(names...)
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

// fakeSync gives a driver without sync_files something like them.
func fakeSync(t *testing.T, d *Device) {
	t.Helper()
	fs := fakes(t, d, "fakeInit", "fakeCreateSemaphore", "fakeQueueSubmit", "fakeGetSemaphoreFd")
	b := d.p.NewBatch()
	defer b.Free()
	b.Call(fs[0], d.dev).Check()
	if err := b.Run(); err != nil {
		t.Fatal(err)
	}
	d.dv.CreateSemaphore, d.dv.QueueSubmit, d.dv.GetSemaphoreFdKHR = fs[1], fs[2], fs[3]
	d.syncFiles = true
}

// Frames and textures come and go while the card is still busy with
// others, from several goroutines, and nothing piles up.
func TestManyFrames(t *testing.T) {
	t.Run("driver", func(t *testing.T) { manyFrames(t, open(t)) })
	t.Run("fake", func(t *testing.T) {
		d := open(t)
		if d.syncFiles {
			t.Skip("the driver has sync_files")
		}
		fakeSync(t, d)
		manyFrames(t, d)
	})
}

func manyFrames(t *testing.T, d *Device) {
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
	if len(d.free)+len(d.flying) > maxFlying+extra+3 || len(d.dying) > 50 {
		t.Errorf("%d free frames, %d in flight, %d objects to destroy", len(d.free), len(d.flying), len(d.dying))
	}
}

// A frame that was large once gives its memory back.
func TestShrink(t *testing.T) {
	d := open(t)
	x := texture2(t, d, device.BGRA8, 1500, 1500, true)
	largest := func() (n int) {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, f := range append(d.free, d.flying...) {
			n = max(n, f.staging.size, f.f.Texels.Cap(), f.b.Held())
		}
		return n
	}
	f := newFrame(t, d)
	f.Upload(x, whole(x), true)
	p := f.Pass(x, device.Keep, [4]float32{})
	fill(f, p, whole(x), image.Rect(5, 5, 9, 9), gfx.RGB(1, 2, 3), device.Over)
	for range 20000 {
		p.Draws = append(p.Draws, p.Draws[0])
		p.Draws[len(p.Draws)-1].Clip.Max.X -= len(p.Draws) % 2
	}
	submit(t, d, f).Wait(time.Minute)
	unused := newFrame(t, d)
	unused.Texels.Append(20 << 20)
	d.Drop(unused)
	if n := largest(); n < 9e6 {
		t.Errorf("only %d bytes after a large upload", n)
	}
	for i := range 310 {
		f := newFrame(t, d)
		c := gfx.RGB(uint8(i), 0, 0)
		fill(f, f.Pass(x, device.Keep, [4]float32{}), image.Rect(0, 0, 1, 1), whole(x), c, device.Over)
		submit(t, d, f).Wait(time.Minute)
	}
	if n := largest(); n > 1<<20 {
		t.Errorf("still %d bytes after small frames", n)
	}
	if got := read(t, d, x).Pixel(0, 0); got != gfx.RGB(309-256, 0, 0) {
		t.Errorf("%v", got)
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
		submit(t, d, newFrame(t, d)).Wait(time.Minute)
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

// When no frame follows a large one, that gives its memory back by itself.
func TestShrinkAtRest(t *testing.T) {
	d := open(t)
	d.mu.Lock()
	d.restIn = 50 * time.Millisecond
	d.mu.Unlock()
	x := texture2(t, d, device.BGRA8, 1500, 1500, true)
	held := func() (n int) {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, f := range slices.Concat(d.free, d.flying) {
			n += f.held()
		}
		return n
	}
	freed := texture2(t, d, device.BGRA8, 1500, 1500, false)
	freed.Free()
	refused := newFrame(t, d)
	refused.Upload(freed, whole(freed), false)
	if _, err := d.Submit(refused); err == nil {
		t.Fatal("an upload to a freed texture was taken")
	}
	small := func() {
		t.Helper()
		for end := time.Now().Add(time.Minute); held() > large; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("still %d bytes", held())
			}
		}
	}
	small()
	for i := range 2 { // and it can be used again
		f := newFrame(t, d)
		b := f.Upload(x, whole(x), false)
		for j := range b {
			b[j] = byte(255 - i*(3-j%4)) // an opaque colour
		}
		submit(t, d, f)
		small()
	}
	d.mu.Lock()
	if len(d.dying) > 0 {
		t.Errorf("%d objects are still to be destroyed", len(d.dying))
	}
	d.mu.Unlock()
	if got := read(t, d, x).Pixel(1499, 1499); got != gfx.RGB(254, 253, 252) {
		t.Errorf("%v", got)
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
		{"too much memory", "no room", func(f *device.Frame) { f.Texels.Append(2 << 30) }},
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
	if f := newFrame(t, d); d.maxStream < 1<<28 {
		f.Instances.Append(d.maxStream + 4)
		if _, err := d.Submit(f); err == nil || !strings.Contains(err.Error(), "the card takes") {
			t.Errorf("too many instances: %v", err)
		}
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
	f := newFrame(t, d)
	fill(f, f.Pass(x, device.Discard, [4]float32{}), whole(x), whole(x), gfx.RGB(1, 2, 3), device.Replace)
	submit(t, d, f)
	if got := read(t, d, x).Pixel(9, 9); got != gfx.RGB(1, 2, 3) {
		t.Errorf("after the mistakes: %v", got)
	}
}

// A card without memory costs a frame or a texture, not the device, and
// leaves nothing behind.
func TestNoMemory(t *testing.T) {
	d := open(t)
	x := texture2(t, d, device.BGRA8, 100, 100, true)
	f := newFrame(t, d)
	fill(f, f.Pass(x, device.Discard, [4]float32{}), whole(x), whole(x), gfx.RGB(1, 2, 3), device.Replace)
	submit(t, d, f)
	no := fakes(t, d, "fakeNoMemory")[0]
	pix := make([]byte, 40000)
	try := map[string]func() error{
		"NewTexture": func() error { _, err := d.NewTexture(device.R8, 5, 5, false); return err },
		"Read":       func() error { return d.Read(x, whole(x), pix, 400) },
		"Submit": func() error {
			f, err := d.NewFrame()
			if err != nil {
				return err
			}
			f.Copy(x, image.Pt(50, 50), x, image.Rect(0, 0, 10, 10))
			_, err = d.Submit(f)
			return err
		},
		"NewFrame": func() error {
			d.collect()
			free := d.free
			for _, x := range free {
				x.shrink()
			}
			d.collect()
			d.free = nil
			defer func() { d.free = append(d.free, free...) }()
			f, err := d.NewFrame()
			if err == nil {
				d.Drop(f)
			}
			return err
		},
	}
	for _, c := range []struct {
		f     *chelper.Func
		tries string
	}{
		{&d.dv.AllocateMemory, "NewTexture Read"},
		{&d.dv.CreateImageView, "NewTexture"},
		{&d.dv.MapMemory, "Read"},
		{&d.dv.EndCommandBuffer, "Submit Read"},
		{&d.dv.QueueSubmit, "Submit Read"},
		{&d.dv.CreateFence, "NewFrame"},
	} {
		for _, name := range strings.Fields(c.tries) {
			real := *c.f
			*c.f = no
			err := try[name]()
			*c.f = real
			if !errors.Is(err, errMemory) || d.Err() != nil {
				t.Errorf("%s without %s: %v, the device: %v", name, real.Name, err, d.Err())
			}
			if err := try[name](); err != nil {
				t.Errorf("%s after that: %v", name, err)
			}
		}
	}
	big := texture2(t, d, device.BGRA8, 1024, 1024, false)
	// Frames that are kept for later have memory that Read could use.
	old := []*device.Frame{newFrame(t, d), newFrame(t, d)}
	for _, f := range old {
		f.Texels.Append(1 << 24)
	}
	for _, f := range old {
		d.Drop(f)
	}
	var all []*chelper.Block
	for size := 1 << 24; size >= 1<<12; size /= 2 {
		for {
			k, err := d.p.Alloc(size)
			if err != nil {
				break
			}
			all = append(all, k)
		}
	}
	if err := d.Read(big, whole(big), make([]byte, 1<<22), 1<<12); err != nil {
		t.Errorf("Read with memory in old frames: %v", err)
	}
	for _, k := range all {
		k.Free()
	}
	if got := read(t, d, x).Pixel(55, 55); got != gfx.RGB(1, 2, 3) {
		t.Errorf("%v", got)
	}

	// The shared memory is used up, by frames that nobody submits.
	var frames []*device.Frame
	for {
		k, err := d.p.Alloc(1 << 24)
		if err != nil {
			break
		}
		defer k.Free()
	}
	for range 300 {
		f, err := d.NewFrame()
		if err != nil {
			break
		}
		f.Texels.Append(1 << 16)
		frames = append(frames, f)
	}
	if _, err := d.Submit(frames[len(frames)-1]); err == nil || d.Err() != nil {
		t.Errorf("Submit without room: %v, the device: %v", err, d.Err())
	}
	for _, f := range frames {
		d.Drop(f)
	}
	for name, f := range try {
		if err := f(); err != nil {
			t.Errorf("%s with room again: %v", name, err)
		}
	}
}

// Freed textures don't wait for a next frame that may never come.
func TestFreeAlone(t *testing.T) {
	d := open(t)
	for range 200 {
		texture2(t, d, device.R8, 5, 5, false).Free()
	}
	if len(d.dying) > 40 {
		t.Errorf("%d textures still wait", len(d.dying))
	}
}

// A card that never finishes a frame is a lost one.
func TestSlow(t *testing.T) {
	d := open(t)
	d.lim.frame = 300 * time.Millisecond
	d.dv.WaitForFences = fakes(t, d, "fakeTimeout")[0]
	x := texture2(t, d, device.R8, 5, 5, false)
	if err := d.Read(x, whole(x), make([]byte, 25), 5); err == nil || !strings.Contains(err.Error(), "didn't draw") || d.Err() == nil {
		t.Errorf("Read = %v, Err = %v", err, d.Err())
	}

	d = open(t)
	f := newFrame(t, d)
	submit(t, d, f)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	fd, err := syscall.Dup(int(r.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	k := f.Private.(*frame)
	k.ticket.fd = fd // never ready
	newFrame(t, d)
	k.sent = k.sent.Add(-d.lim.frame)
	if _, err := d.NewFrame(); err == nil || !strings.Contains(err.Error(), "didn't draw") {
		t.Errorf("NewFrame = %v", err)
	}
}

// Close doesn't wait for a call that takes long, nor does Err.
func TestCloseBusy(t *testing.T) {
	d := open(t)
	d.dv.QueueSubmit = fakes(t, d, "fakeHang")[0]
	f := newFrame(t, d)
	done := make(chan error)
	go func() { _, err := d.Submit(f); done <- err }()
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	if err := d.Err(); err != nil {
		t.Error(err)
	}
	d.Close()
	if err := <-done; err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("Submit = %v", err)
	}
	if e := time.Since(start); e > 2*time.Second {
		t.Errorf("Close took %v", e)
	}
	if _, err := d.NewFrame(); err == nil {
		t.Error("NewFrame worked")
	}
	d.Close()
}

// When the driver dies, everything returns an error, and soon.
func TestLost(t *testing.T) {
	d := open(t)
	x := texture2(t, d, device.BGRA8, 10, 10, true)
	f := newFrame(t, d)
	k := submit(t, d, f)
	lib, err := d.p.Open("libc.so.6")
	if err != nil {
		t.Fatal(err)
	}
	abort, err := lib.Funcs("abort")
	if err != nil {
		t.Fatal(err)
	}
	pending := newFrame(t, d)
	pending.Pass(x, device.Discard, [4]float32{})
	b := d.p.NewBatch()
	b.Call(abort[0])
	b.Run()
	k.Wait(time.Second)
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
	if d.Err() == nil {
		t.Error("Err = nil")
	}
	d.Drop(pending)
	x.Free()
}

func TestOpen(t *testing.T) {
	open(t)
	if _, err := Open(Options{Software: true, Name: "no such card"}); err == nil || !strings.Contains(err.Error(), "another name") {
		t.Errorf("Open = %v", err)
	}
	if _, err := Open(Options{Software: true, Card: 1}); err == nil {
		t.Error("Open found a card that isn't there")
	}
}

var update = flag.Bool("update", false, "compile the shaders")

// TestShaders compares the compiled shaders with their source.
func TestShaders(t *testing.T) {
	files, err := filepath.Glob("shaders/*.spv")
	if err != nil {
		t.Fatal(err)
	}
	sources, _ := filepath.Glob("shaders/*.[vf][er][ra][tg]")
	compiler, err := exec.LookPath("glslangValidator")
	if err != nil {
		if *update {
			t.Fatal(err)
		}
		missing(t, "no glslangValidator")
	}
	if !*update && len(files) != len(sources) {
		t.Errorf("%d sources, %d compiled", len(sources), len(files))
	}
	for _, s := range sources {
		out := filepath.Join(t.TempDir(), "out.spv")
		if msg, err := exec.Command(compiler, "-V", "--target-env", "vulkan1.3", "-o", out, s).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, msg)
		}
		want, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if *update {
			if err := os.WriteFile(s+".spv", want, 0o666); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(s + ".spv")
		if err != nil {
			t.Fatal(err)
		}
		// The third word is the compiler's version.
		if len(got) < 12 || len(want) < 12 || !bytes.Equal(got[12:], want[12:]) {
			t.Errorf("%s.spv doesn't match its source; run go generate", s)
		}
	}
}

func BenchmarkFrame(b *testing.B) {
	d := open(b)
	b.Log(d.Info().Name)
	x := texture2(b, d, device.BGRA8, 1920, 1080, true)
	for _, n := range []int{1, 1000, 20000} {
		b.Run("", func(b *testing.B) {
			for b.Loop() {
				f := newFrame(b, d)
				p := f.Pass(x, device.Clear, [4]float32{})
				first := 0
				for i := range n {
					k := device.Add(&f.Instances, device.Instance{X0: int16(i % 1900), Y0: int16(i / 1900 * 20), X1: int16(i%1900 + 8), Y1: int16(i/1900*20 + 16), Paint: 0xff000000})
					if i == 0 {
						first = k
					}
				}
				p.Draws = append(p.Draws, device.Draw{Blend: device.Over, Clip: whole(x), First: first, Count: n})
				submit(b, d, f).Wait(time.Minute)
			}
		})
	}
}

func TestGrown(t *testing.T) {
	d := open(t)
	d.driver = 0
	submit(t, d, newFrame(t, d))
	if n := d.Grown(); n != 0 {
		t.Errorf("another driver keeps %d bytes", n)
	}
	d.driver = nvidiaDriver
	n := d.Grown()
	for range 3 {
		submit(t, d, newFrame(t, d))
	}
	if g := d.Grown() - n; g != 3*32 {
		t.Errorf("3 frames leave %d bytes", g)
	}
}
