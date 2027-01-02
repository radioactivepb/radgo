//go:build arm64

package remote_test

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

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

func (d *failing) Taken(k device.Ticket, timeout time.Duration) error {
	if d.frames == 3 && d.how == "hang later" {
		ffi.Call(objc.Func("sleep"), 1000)
	}
	return d.Device.Taken(k, timeout)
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
	x, err := d.NewShared(device.BGRA8, s.Ref, w, h)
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

// A helper takes IOSurfaces of floats too, and makes what drawing on them
// needs while frames go on.
func TestWidePicture(t *testing.T) {
	d := open(t, "")
	done := make(chan error, 1)
	go func() { done <- d.Prepare(device.RGBA16F) }()
	s, err := darwin.NewWideSurface(70, 30)
	if err != nil {
		t.Fatal(err)
	}
	x, err := d.NewShared(device.RGBA16F, s.Ref, 70, 30)
	if err != nil {
		t.Fatal(err)
	}
	p := &picture{s, x}
	defer p.free()
	k, err := p.fill(d, 60)
	if err != nil {
		t.Fatal(err)
	}
	if !k.Wait(10 * time.Second) {
		t.Fatal("the frame isn't drawn")
	}
	p.check(t, 60)
	if err := <-done; err != nil {
		t.Error(err)
	}
	if err := d.Err(); err != nil {
		t.Error(err)
	}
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
		n := p.W * p.tex.Format().Size()
		if row := pix[y*p.Stride:][:n]; !bytes.Equal(row, bytes.Repeat([]byte{c}, n)) {
			t.Fatalf("row %d is wrong: it begins with %v, want %d", y, row[:4], c)
		}
	}
}

// ports returns how many Mach ports this process knows.
func ports(t *testing.T) int {
	t.Helper()
	var names, types uintptr
	var n, m uint32
	self := uintptr(uint32(ffi.Deref(objc.Func("mach_task_self_"))))
	if r := ffi.Call(objc.Func("mach_port_names"), self, uintptr(unsafe.Pointer(&names)), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&types)), uintptr(unsafe.Pointer(&m))); uint32(r) != 0 {
		t.Fatalf("mach_port_names: %#x", uint32(r))
	}
	return int(n)
}

// The helper draws on the app's IOSurfaces, of all sizes, and nothing of
// them is left.
func TestPictures(t *testing.T) {
	d := open(t, "")
	before := 0
	for i := range 200 {
		if i == 50 {
			before = ports(t)
		}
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
	if n := ports(t); n > before+20 {
		t.Errorf("%d Mach ports after 200 pictures, %d after 50", n, before)
	}
	if _, err := d.NewShared(device.BGRA8, 0, 10, 10); err == nil {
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
	for _, how := range []string{"bad memory access", "abort", "exit", "hang", "hang later"} {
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
			if strings.HasPrefix(how, "hang") {
				if !errors.Is(err, device.ErrBusy) || took < 900*time.Millisecond {
					t.Errorf("a frame for a driver that hangs: %v after %v", err, took)
				}
				for d.Err() == nil && time.Since(begin) < 10*time.Second {
					time.Sleep(10 * time.Millisecond)
				}
				err, took, limit = d.Err(), time.Since(begin), 7*time.Second
			} else if errors.Is(err, device.ErrBusy) { // a slow machine
				<-d.Lost()
				err, limit = d.Err(), 10*time.Second
			}
			if !errors.Is(err, remote.ErrEnded) || took > limit {
				t.Errorf("after %v: %v", took, err)
			}
			t.Logf("known after %v: %v", took, err)
			want := map[string]string{"bad memory access": "SIG", "abort": "SIG", "exit": "exit status 3", "hang": "answered", "hang later": "answered"}[how]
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

// No helper is left when the app is killed, not even one with a driver that
// hangs.
func TestAppKilled(t *testing.T) {
	const variable = "RADGO_TEST_KILLED_APP"
	if how := os.Getenv(variable); how != "" { // this is the app
		d := open(t, strings.TrimSuffix(how, "-"))
		p, err := newPicture(d, 100, 100)
		if err != nil {
			t.Fatal(err)
		}
		for i := range byte(3) {
			if _, err := p.fill(d, i); err != nil && !errors.Is(err, device.ErrBusy) {
				t.Fatal(err)
			}
		}
		fmt.Println("ready")
		time.Sleep(time.Hour)
	}
	open(t, "").Close() // or there is nothing to test
	for _, how := range []string{"-", "hang"} {
		app := exec.Command(os.Args[0], "-test.run=^TestAppKilled$")
		app.Env = append(os.Environ(), variable+"="+how)
		out, err := app.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := app.Start(); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(out).ReadString('\n')
		children, _ := exec.Command("pgrep", "-P", strconv.Itoa(app.Process.Pid)).Output()
		_ = app.Process.Kill()
		begin := time.Now()
		_ = app.Wait()
		if line != "ready\n" {
			t.Fatalf("%s: the app says %q, %v", how, line, err)
		}
		helper, err := strconv.Atoi(strings.TrimSpace(string(children)))
		if err != nil {
			t.Fatalf("%s: the app's children: %q", how, children)
		}
		for syscall.Kill(helper, 0) == nil {
			if time.Since(begin) > 5*time.Second {
				_ = syscall.Kill(helper, syscall.SIGKILL)
				t.Fatalf("%s: the helper is left", how)
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Logf("%s: the helper ended %v after the app", how, time.Since(begin).Round(time.Millisecond))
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
		// A slow card may be busy with the frames so far: that isn't
		// the end of the helper.
		for n := 0; (err == nil || errors.Is(err, device.ErrBusy)) && time.Since(begin) < 10*time.Second; n++ {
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
