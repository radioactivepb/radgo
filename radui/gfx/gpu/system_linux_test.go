//go:build amd64 || arm64

package gpu

import (
	"bytes"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/chelper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	_ "git.radon.win/radon/radgo/radui/gfx/gpu/internal/helper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// validate turns on the validation layer, if it is installed, once, before
// the first helper starts.
var validate = sync.OnceFunc(func() {
	if _, err := os.Stat("/usr/share/vulkan/explicit_layer.d/VkLayer_khronos_validation.json"); err == nil {
		os.Setenv("VK_INSTANCE_LAYERS", "VK_LAYER_KHRONOS_validation")
		os.Setenv("VK_LAYER_VALIDATE_SYNC", "1")
	}
})

// errCrash is what opening a card returns when its driver crashes, errAway
// when there is no memory.
var errCrash, errAway error = chelper.ErrEnded, &chelper.CallError{Func: "vkCreateDevice", Result: -2}

// remotely has the tests draw through package remote, as on other systems.
var remotely = os.Getenv("RADUI_GPU_REMOTE") != ""

func openTest(name string, log func(string)) (device.Device, error) {
	validate()
	filter := func(s string) {
		if strings.Contains(s, "VUID") || strings.Contains(s, "Validation") {
			log(s)
		}
	}
	if remotely {
		d, err := remote.Open(remote.Options{Software: true, Name: name, Log: filter})
		if err != nil {
			return nil, err // not a nil *remote.Device
		}
		return d, nil
	}
	d, err := vulkan.Open(vulkan.Options{Software: true, Name: name, Log: filter})
	if err != nil {
		return nil, err // not a nil *vulkan.Device
	}
	return d, nil
}

func left(t *testing.T) int { return len(helpers(t)) }

func held(t *testing.T) int {
	l, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	return len(l)
}

// lose kills the helper.
func lose(t *testing.T, _ device.Device) {
	t.Helper()
	pids := helpers(t)
	if len(pids) != 1 {
		t.Fatalf("helpers %v", pids)
	}
	if err := syscall.Kill(pids[0], syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
}

// helpers returns the processes that this one started and that still run.
func helpers(t *testing.T) []int {
	t.Helper()
	dirs, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + d.Name() + "/stat")
		if err != nil {
			continue
		}
		// pid (name) state ppid ...
		fields := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
		if len(fields) > 1 && fields[1] == strconv.Itoa(os.Getpid()) && fields[0] != "Z" {
			pids = append(pids, pid)
		}
	}
	return pids
}

// testRegistry is a registry without globals on a connection that nothing
// reads.
func testRegistry(t *testing.T) *wayland.Registry {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(fds[1]) })
	f := os.NewFile(uintptr(fds[0]), "")
	defer f.Close()
	c, err := net.FileConn(f)
	if err != nil {
		t.Fatal(err)
	}
	d := wayland.NewConn(c.(*net.UnixConn))
	t.Cleanup(func() { d.Conn().Close() })
	reg, err := d.GetRegistry()
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// refused checks that a display of the renderer can't draw, for good, and
// says why.
func refused(t *testing.T, d render.Display, why string) {
	t.Helper()
	for range 2 {
		w, err := d.NewWindow(nil, render.WindowOptions{})
		if w != nil || !errors.Is(err, render.ErrUnsupported) || !strings.Contains(err.Error(), why) {
			t.Errorf("NewWindow = %v, %v, want an error with %q", w, err, why)
		}
	}
	if d.Card().Name != "" {
		t.Errorf("Card = %q", d.Card())
	}
	d.Close()
}

func TestDisplayOff(t *testing.T) {
	for _, s := range []string{"off", "OFF", "0", "false", "no"} {
		t.Setenv("RADUI_GPU", s)
		refused(t, New(nil).WindowRenderer().Wayland(testRegistry(t)), "turned off by RADUI_GPU")
	}
	gone(t)
}

func TestDisplayNoDmabuf(t *testing.T) {
	t.Setenv("RADUI_GPU", "")
	refused(t, New(nil).WindowRenderer().Wayland(testRegistry(t)), "zwp_linux_dmabuf_v1")
}

// Without a Vulkan driver the window stays on the CPU renderer.
func TestDisplayNoDriver(t *testing.T) {
	t.Setenv("VK_DRIVER_FILES", "/nonexistent/driver.json")
	t.Setenv("VK_ICD_FILENAMES", "/nonexistent/driver.json")
	woken := make(chan struct{}, 4)
	sc := &testScreen{t: t, ring: 1}
	x := &waylandDisplay{display: display{cards: newCards(), cacheBytes: 1 << 20, show: sc, wake: func() { woken <- struct{}{} }}}
	d := &x.display
	w, err := d.newWindow(render.WindowOptions{}, nil)
	if w != nil || err != nil {
		t.Fatalf("NewWindow = %v, %v while opening", w, err)
	}
	select {
	case <-woken:
	case <-time.After(30 * time.Second):
		t.Fatal("not woken")
	}
	refused(t, x, "")
	if len(sc.chains) != 0 || d.opens() != 0 { // it wasn't lost
		t.Errorf("%d chains, opened %d times", len(sc.chains), d.opens())
	}
	gone(t)
}
