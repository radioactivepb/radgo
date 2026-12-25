//go:build arm64

package remote_test

import (
	"bytes"
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/metal"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// This test program's helpers can have a driver that fails: the card's name
// says how, and that happens to the third frame.
func init() {
	if !remote.Wanted() {
		return
	}
	remote.Serve(remote.System{
		Open: func(o remote.Options) (device.Device, error) {
			d, err := metal.Open(metal.Options{})
			if err != nil {
				return nil, err
			}
			return &failing{Device: d, how: o.Name}, nil
		},
		Order: remote.OrderShared,
	})
}

type failing struct {
	*metal.Device
	how    string
	frames int
}

func (d *failing) Submit(f *device.Frame) (device.Ticket, error) {
	if d.frames++; d.frames == 3 {
		switch d.how {
		case "bad memory access":
			ffi.Call(objc.Func("strlen"), 1)
		case "abort":
			ffi.Call(objc.Func("abort"))
		case "exit":
			ffi.Call(objc.Func("_exit"), 3)
		case "hang":
			ffi.Call(objc.Func("sleep"), 1000)
		}
	}
	return d.Device.Submit(f)
}

func open(t *testing.T, how string) *remote.Device {
	t.Helper()
	if err := darwin.Load(); err != nil {
		t.Fatal(err)
	}
	d, err := remote.Open(remote.Options{Name: how})
	if err != nil {
		if os.Getenv("RADUI_GPU_TEST") != "" || errors.Is(err, remote.ErrStart) {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	t.Cleanup(d.Close)
	return d
}

// picture is an IOSurface that the helper draws on.
type picture struct {
	*darwin.Surface
	tex device.Texture
}

func newPicture(d *remote.Device, w, h int) (*picture, error) {
	s, err := darwin.NewSurface(w, h)
	if err != nil {
		return nil, err
	}
	x, err := d.NewShared(s.Ref, w, h)
	if err != nil {
		s.Release()
		return nil, err
	}
	return &picture{s, x}, nil
}

func (p *picture) free() {
	p.tex.Free()
	p.Release()
}

// fill has all bytes of the picture be c, and waits until the driver has the
// frame.
func (p *picture) fill(d *remote.Device, c byte) (device.Ticket, error) {
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	b := f.Upload(p.tex, image.Rect(0, 0, p.W, p.H), false)
	for i := range b {
		b[i] = c
	}
	k, err := d.Submit(f)
	if err != nil {
		return nil, err
	}
	return k, d.Scheduled(k)
}

// check looks at the picture as the screen does.
func (p *picture) check(t *testing.T, c byte) {
	t.Helper()
	pix, err := p.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Unlock()
	for y := range p.H {
		if row := pix[y*p.Stride:][:4*p.W]; !bytes.Equal(row, bytes.Repeat([]byte{c}, 4*p.W)) {
			t.Fatalf("row %d is wrong: it begins with %v, want %d", y, row[:4], c)
		}
	}
}

// The helper draws on the app's IOSurfaces, of all sizes.
func TestPictures(t *testing.T) {
	d := open(t, "")
	for i := range 200 {
		p, err := newPicture(d, 100+i, 300-i)
		if err != nil {
			t.Fatal(err)
		}
		for c := range byte(2) {
			k, err := p.fill(d, byte(i)+c)
			if err != nil {
				t.Fatal(err)
			}
			if !k.Wait(10 * time.Second) {
				t.Fatal("the frame isn't drawn")
			}
			p.check(t, byte(i)+c)
		}
		p.free()
	}
	if _, err := d.NewShared(0, 10, 10); err == nil {
		t.Error("NewShared without a surface")
	}
	if p, err := newPicture(d, 10, 10); err != nil {
		t.Errorf("after a mistake: %v", err)
	} else {
		p.free()
	}
}

// reports returns how many reports macOS has written about crashes of this
// program.
func reports(t *testing.T) int {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	list, _ := filepath.Glob(filepath.Join(home, "Library/Logs/DiagnosticReports", filepath.Base(exe)+"*"))
	return len(list)
}

// However the driver fails, the app soon knows, what the window shows stays,
// and another helper can draw. macOS doesn't tell the user about a crash.
func TestDriverFails(t *testing.T) {
	before := reports(t)
	for _, how := range []string{"bad memory access", "abort", "exit", "hang"} {
		t.Run(how, func(t *testing.T) {
			d := open(t, how)
			shown, err := newPicture(d, 200, 100)
			if err != nil {
				t.Fatal(err)
			}
			defer shown.free()
			next, err := newPicture(d, 200, 100)
			if err != nil {
				t.Fatal(err)
			}
			defer next.free()
			for _, c := range []byte{10, 20} {
				if k, err := shown.fill(d, c); err != nil {
					t.Fatal(err)
				} else if !k.Wait(10 * time.Second) {
					t.Fatal("the frame isn't drawn")
				}
			}
			begin := time.Now()
			_, err = next.fill(d, 30)
			took, limit := time.Since(begin), 1500*time.Millisecond
			if how == "hang" {
				if !errors.Is(err, device.ErrBusy) || took < 900*time.Millisecond {
					t.Errorf("a frame for a driver that hangs: %v after %v", err, took)
				}
				for d.Err() == nil && time.Since(begin) < 10*time.Second {
					time.Sleep(10 * time.Millisecond)
				}
				err, took, limit = d.Err(), time.Since(begin), 7*time.Second
			}
			if !errors.Is(err, remote.ErrEnded) || took > limit {
				t.Errorf("after %v: %v", took, err)
			}
			t.Logf("known after %v: %v", took, err)
			want := map[string]string{"bad memory access": "SIG", "abort": "SIG", "exit": "exit status 3", "hang": "answered"}[how]
			if err != nil && !strings.Contains(err.Error(), want) {
				t.Errorf("the error doesn't say %q", want)
			}
			shown.check(t, 20)
			if _, err := newPicture(d, 10, 10); !errors.Is(err, remote.ErrEnded) {
				t.Errorf("a new picture afterwards: %v", err)
			}
			again := open(t, "")
			p, err := newPicture(again, 200, 100)
			if err != nil {
				t.Fatal(err)
			}
			defer p.free()
			if _, err := p.fill(again, 40); err != nil {
				t.Fatal(err)
			}
			p.check(t, 40)
		})
	}
	time.Sleep(time.Second)
	if n := reports(t) - before; n > 0 {
		t.Errorf("macOS wrote %d crash reports", n)
	}
}

// The helper can end at any time: nothing waits for ever, and nothing is
// used that is gone.
func TestKilledAnywhere(t *testing.T) {
	for i := range 25 {
		d := open(t, "")
		stop := time.AfterFunc(time.Duration(i)*300*time.Microsecond, d.Kill)
		begin := time.Now()
		var err error
		for n := 0; err == nil && time.Since(begin) < 10*time.Second; n++ {
			var p *picture
			if p, err = newPicture(d, 300+n%7, 200); err == nil {
				_, err = p.fill(d, byte(n))
				p.free()
			}
		}
		stop.Stop()
		if !errors.Is(err, remote.ErrEnded) {
			t.Fatalf("%d: %v", i, err)
		}
		d.Close()
	}
}

func BenchmarkFrame(b *testing.B) {
	if err := darwin.Load(); err != nil {
		b.Fatal(err)
	}
	d, err := remote.Open(remote.Options{})
	if err != nil {
		b.Skip(err)
	}
	defer d.Close()
	p, err := newPicture(d, 64, 64)
	if err != nil {
		b.Fatal(err)
	}
	defer p.free()
	for b.Loop() {
		k, err := p.fill(d, 1) // until the driver has it
		if err != nil {
			b.Fatal(err)
		}
		k.Wait(time.Second)
	}
}
