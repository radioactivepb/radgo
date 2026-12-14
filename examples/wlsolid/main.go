//go:build linux

// Command wlsolid opens a Wayland window and fills it with a slowly cycling
// colour. It exercises the wayland package end to end: no cgo, no libraries
// beyond the Go standard library.
//
//	CGO_ENABLED=0 go run ./examples/wlsolid
package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"git.radon.win/radon/radlib-go/v2/sys/memfd"
	"git.radon.win/radon/radui-go/v2/platform/wayland"
)

func main() {
	frames := flag.Int("frames", 0, "exit after this many presented frames (0 = run until closed)")
	flag.Parse()
	if err := run(*frames); err != nil {
		log.Fatal(err)
	}
}

type window struct {
	conn    *wayland.Conn
	shm     *wayland.Shm
	surface *wayland.Surface

	width, height int32
	file          *memfd.File
	pool          *wayland.ShmPool
	buffers       [2]*wayland.Buffer
	busy          [2]bool
	poolW, poolH  int32

	tick       int
	configured bool
	closed     bool
}

func run(maxFrames int) error {
	display, err := wayland.Dial()
	if err != nil {
		return err
	}
	conn := display.Conn()
	defer conn.Close()

	reg, err := display.GetRegistry()
	if err != nil {
		return err
	}
	if err := conn.Roundtrip(); err != nil {
		return err
	}

	comp := &wayland.Compositor{}
	shm := &wayland.Shm{}
	wm := &wayland.WmBase{}
	for _, b := range []struct {
		iface string
		ver   uint32
		p     *wayland.Proxy
		obj   wayland.Object
	}{
		{"wl_compositor", 4, &comp.Proxy, comp},
		{"wl_shm", 1, &shm.Proxy, shm},
		{"xdg_wm_base", 1, &wm.Proxy, wm},
	} {
		g, ok := reg.Find(b.iface)
		if !ok {
			return fmt.Errorf("compositor does not offer %s", b.iface)
		}
		if err := reg.Bind(g, b.ver, b.p, b.obj); err != nil {
			return err
		}
	}

	w := &window{conn: conn, shm: shm, width: 640, height: 400}
	if w.surface, err = comp.CreateSurface(); err != nil {
		return err
	}
	xs, err := wm.GetXdgSurface(w.surface)
	if err != nil {
		return err
	}
	top, err := xs.GetToplevel()
	if err != nil {
		return err
	}
	top.OnConfigure = func(width, height int32, _ []uint32) {
		if width > 0 && height > 0 {
			w.width, w.height = width, height
		}
	}
	top.OnClose = func() { w.closed = true }
	xs.OnConfigure = func(uint32) { w.configured = true }
	top.SetTitle("wlsolid")
	top.SetAppID("wlsolid")
	if err := w.surface.Commit(); err != nil { // empty commit asks for the first configure
		return err
	}
	for !w.configured {
		if err := conn.Dispatch(); err != nil {
			return err
		}
	}

	presented := 0
	var draw func()
	draw = func() {
		if err := w.draw(); err != nil {
			log.Fatal(err)
		}
		cb, err := w.surface.Frame()
		if err != nil {
			log.Fatal(err)
		}
		cb.OnDone = func(uint32) {
			presented++
			if maxFrames > 0 && presented >= maxFrames {
				w.closed = true
				return
			}
			draw()
		}
		if err := w.surface.Commit(); err != nil {
			log.Fatal(err)
		}
	}
	draw()

	for !w.closed {
		if err := conn.Dispatch(); err != nil {
			return err
		}
	}
	fmt.Fprintf(os.Stderr, "wlsolid: %d frames presented at %dx%d\n", presented, w.width, w.height)
	return nil
}

// ensureBuffers (re)creates a double-buffered pool for the current size.
func (w *window) ensureBuffers() error {
	if w.pool != nil && w.poolW == w.width && w.poolH == w.height {
		return nil
	}
	for i, b := range w.buffers {
		if b != nil {
			b.Destroy()
			w.buffers[i] = nil
		}
	}
	if w.pool != nil {
		w.pool.Destroy()
		w.file.Close()
	}
	stride := w.width * 4
	size := int(stride * w.height)
	f, err := memfd.Create("wlsolid", size*2)
	if err != nil {
		return err
	}
	pool, err := w.shm.CreatePool(f.FD, int32(size*2))
	if err != nil {
		return err
	}
	w.file, w.pool, w.poolW, w.poolH = f, pool, w.width, w.height
	for i := range w.buffers {
		b, err := pool.CreateBuffer(int32(i*size), w.width, w.height, stride, wayland.FormatXRGB8888)
		if err != nil {
			return err
		}
		i := i
		b.OnRelease = func() { w.busy[i] = false }
		w.buffers[i] = b
		w.busy[i] = false
	}
	return nil
}

func (w *window) draw() error {
	if err := w.ensureBuffers(); err != nil {
		return err
	}
	idx := 0
	if w.busy[0] {
		idx = 1
	}
	if w.busy[idx] {
		return nil // both buffers held by the compositor; skip this frame
	}
	size := int(w.width * w.height * 4)
	px := w.file.Data[idx*size : (idx+1)*size]

	// Cycle the hue; XRGB8888 is little-endian B, G, R, X.
	w.tick++
	r, g, b := hue(w.tick % 360)
	for i := 0; i < len(px); i += 4 {
		px[i], px[i+1], px[i+2], px[i+3] = b, g, r, 0xff
	}
	w.busy[idx] = true
	if err := w.surface.Attach(w.buffers[idx], 0, 0); err != nil {
		return err
	}
	return w.surface.DamageBuffer(0, 0, w.width, w.height)
}

func hue(h int) (r, g, b byte) {
	x := byte(255 * (60 - abs(h%120-60)) / 60)
	switch h / 60 {
	case 0:
		return 255, x, 0
	case 1:
		return x, 255, 0
	case 2:
		return 0, 255, x
	case 3:
		return 0, x, 255
	case 4:
		return x, 0, 255
	default:
		return 255, 0, x
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
