//go:build linux && (amd64 || arm64)

package vulkan

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device/devicetest"
	"git.radon.win/radon/radgo/radui/internal/shade"
)

func TestPrograms(t *testing.T) {
	devicetest.Programs(t, func(t testing.TB) device.Device { return open(t) })
}

func TestRations(t *testing.T) {
	devicetest.Rations(t, func(t testing.TB) device.Device { return open(t) })
}

func effectCode(t testing.TB) []byte {
	t.Helper()
	p, err := shade.Compile("void mainImage(out vec4 c, in vec2 p) { c = vec4(fract(p.x * 0.1), 0.0, 0.0, 1.0); }")
	if err != nil {
		t.Fatal(err)
	}
	code, err := p.SPIRV()
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// TestMaker looks at the second helper: that one that ends in the middle
// costs only a program, that it goes when it isn't needed, and that nobody
// waits for it on Close.
func TestMaker(t *testing.T) {
	d := open(t)
	if d.info.Programs == device.NoPrograms {
		t.Skip("no programs")
	}
	code := effectCode(t)
	first := func() device.Program {
		p, err := d.NewProgram(code, device.BGRA8)
		if err != nil {
			t.Fatal(err)
		}
		<-p.Done()
		return p
	}
	if err := first().Err(); err != nil {
		t.Fatal(err)
	}
	d.maker.mu.Lock()
	second := d.maker.d
	second.p.Close() // as when its driver crashes
	d.maker.mu.Unlock()
	if err := first().Err(); err != nil {
		t.Error("a new helper isn't started:", err)
	}
	d.maker.rest()
	if d.maker.d != nil {
		t.Error("the second helper stays")
	}
	p, err := d.NewProgram(code, device.BGRA8)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	select {
	case <-p.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("a program of a closed device is still made")
	}
	if p.Err() == nil {
		t.Error("a program of a closed device can be used")
	}
	if _, err := d.NewProgram(code, device.BGRA8); err == nil {
		t.Error("a closed device takes programs")
	}
}

// A program that nobody wants any more when its turn comes isn't made.
func TestMakerSkips(t *testing.T) {
	d := open(t)
	if d.info.Programs == device.NoPrograms {
		t.Skip("no programs")
	}
	d.maker.mu.Lock() // it is busy with another one
	p, err := d.NewProgram(effectCode(t), device.BGRA8)
	if err != nil {
		t.Fatal(err)
	}
	p.Free()
	d.maker.mu.Unlock()
	<-p.Done()
	d.maker.mu.Lock()
	defer d.maker.mu.Unlock()
	if p.Err() == nil || d.maker.d != nil {
		t.Errorf("a program that was freed is made all the same: %v", p.Err())
	}
}

// TestCacheTaken finds out how long the first helper needs with what the
// second one has made, and without.
func TestCacheTaken(t *testing.T) {
	d := open(t)
	if d.info.Programs == device.NoPrograms {
		t.Skip("no programs")
	}
	code := effectCode(t)
	start := time.Now()
	data, err := d.maker.make(code, device.BGRA8, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	made := time.Since(start)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.layEffects(); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][]byte{data, nil} {
		start = time.Now()
		p, _, err := d.effectPipeline(code, device.BGRA8, c, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%d bytes: %v; the second helper took %v", len(c), time.Since(start), made)
		d.dying = append(d.dying, dead{pipeline: p})
	}
}
