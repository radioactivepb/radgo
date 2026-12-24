//go:build linux

package window

import (
	"io"
	"os"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
)

// wlClipFake adds wl_seat and wl_data_device_manager to the fake
// compositor: it records the offers and selection of the client's
// sources and serves another client's offer from offered.
type wlClipFake struct {
	*wlFake
	mu       sync.Mutex
	dev      uint32              // the client's wl_data_device
	srcMimes map[uint32][]string // offered types by wl_data_source
	selected uint32              // the source of the last set_selection
	offered  map[string][]byte   // another client's offer, by type
	huge     string              // a type served without end
	hold     chan struct{}       // if set, data goes out once it is closed
}

func newWlClipFake(t *testing.T) *wlClipFake {
	c := &wlClipFake{srcMimes: map[uint32][]string{}}
	c.wlFake = newWlFake(t, wlFakeOptions{
		Globals: []wlFakeGlobal{{"wl_seat", 9}, {"wl_data_device_manager", 3}},
		Hook:    c.hook,
	})
	return c
}

func (c *wlClipFake) hook(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
	u := func(i int) uint32 { return wle.Uint32(a[4*i:]) }
	switch iface {
	case "wl_data_device_manager":
		switch op {
		case 0:
			s.bind(u(0), "wl_data_source")
		case 1:
			s.bind(u(0), "wl_data_device")
			c.mu.Lock()
			c.dev = u(0)
			c.mu.Unlock()
		}
		return true
	case "wl_data_source":
		if op == 0 {
			m, _ := str(a)
			c.mu.Lock()
			c.srcMimes[id] = append(c.srcMimes[id], m)
			c.mu.Unlock()
		}
		return true
	case "wl_data_device":
		if op == 1 { // set_selection(source, serial)
			c.mu.Lock()
			c.selected = u(0)
			c.mu.Unlock()
		}
		return true
	case "wl_data_offer":
		if op == 1 { // receive(mime, fd)
			m, _ := str(a)
			fd := s.takeFD()
			c.mu.Lock()
			data, ok := c.offered[m]
			huge, hold := m == c.huge, c.hold
			c.mu.Unlock()
			f := os.NewFile(uintptr(fd), "offer")
			go func() {
				defer f.Close()
				if hold != nil {
					<-hold
				}
				if huge {
					chunk := make([]byte, 1<<20)
					for {
						if _, err := f.Write(chunk); err != nil {
							return // the reader gave up
						}
					}
				}
				if ok {
					f.Write(data)
				}
			}()
		}
		return true
	}
	return false
}

// offer makes another client's selection with data by type.
func (c *wlClipFake) offer(data map[string][]byte, huge string) {
	c.mu.Lock()
	c.offered, c.huge = data, huge
	dev := c.dev
	c.mu.Unlock()
	id := c.newID("wl_data_offer")
	c.send(dev, 0, id) // data_offer
	types := []string{}
	for m := range data {
		types = append(types, m)
	}
	slices.Sort(types)
	if huge != "" {
		types = append(types, huge)
	}
	for _, m := range types {
		c.send(id, 0, m) // offer
	}
	c.send(dev, 5, id) // selection
}

// sendFD sends wl_data_source.send(mime, fd) to source src.
func (c *wlClipFake) sendFD(src uint32, mime string, fd int) {
	body := wle.AppendUint32(nil, uint32(len(mime)+1))
	body = append(body, mime...)
	body = append(body, 0)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	m := wle.AppendUint32(nil, src)
	m = wle.AppendUint32(m, uint32(8+len(body))<<16|1)
	m = append(m, body...)
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.conn.WriteMsgUnix(m, syscall.UnixRights(fd), nil)
}

func TestWaylandFakeRichClipboard(t *testing.T) {
	t.Setenv("RADUI_BACKEND", "wayland")
	c := newWlClipFake(t)
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if a.be.(*wlBackend).clip.dev == nil {
		t.Fatal("no data device")
	}

	// Copy: every type is offered, with the text aliases.
	png := []byte("\x89PNG fake")
	if err := w.SetClipboardData(map[string][]byte{MimeText: []byte("hi"), MimeHTML: []byte("<b>hi</b>"), MimePNG: png}); err != nil {
		t.Fatal(err)
	}
	png[1] = 'X' // the clipboard has its own copy
	wlPump(t, a, "set_selection", func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.selected != 0 })
	c.mu.Lock()
	src, mimes := c.selected, slices.Clone(c.srcMimes[c.selected])
	c.mu.Unlock()
	for _, m := range []string{MimeHTML, MimePNG, MimeText, "UTF8_STRING", "text/plain"} {
		if !slices.Contains(mimes, m) {
			t.Errorf("%s not offered: %v", m, mimes)
		}
	}
	if got := a.ClipboardTypes(); !slices.Equal(got, []string{MimeText, MimePNG, MimeHTML}) {
		t.Errorf("own types %v", got)
	}
	if d, ok := a.ClipboardData(MimePNG); !ok || string(d) != "\x89PNG fake" {
		t.Errorf("own PNG %q %v", d, ok)
	}
	if s, ok := a.Clipboard(); !ok || s != "hi" {
		t.Errorf("own text %q %v", s, ok)
	}
	if _, ok := a.ClipboardData("image/gif"); ok {
		t.Error("own data has image/gif")
	}

	// Another client pastes: the source serves each type.
	for mime, want := range map[string]string{MimeHTML: "<b>hi</b>", "UTF8_STRING": "hi", MimePNG: "\x89PNG fake"} {
		var p [2]int
		if err := syscall.Pipe2(p[:], syscall.O_CLOEXEC); err != nil {
			t.Fatal(err)
		}
		c.sendFD(src, mime, p[1])
		syscall.Close(p[1])
		got := make(chan string, 1)
		go func() {
			f := os.NewFile(uintptr(p[0]), "paste")
			b, _ := io.ReadAll(f)
			f.Close()
			got <- string(b)
		}()
		var s string
		wlPump(t, a, "send "+mime, func() bool {
			select {
			case s = <-got:
				return true
			default:
				return false
			}
		})
		if s != want {
			t.Errorf("served %s: %q, want %q", mime, s, want)
		}
	}

	// Paste from another client.
	c.send(src, 2) // wl_data_source.cancelled: another client took it
	c.offer(map[string][]byte{MimeHTML: []byte("<i>x</i>"), "UTF8_STRING": []byte("x"), MimeURIList: []byte("file:///tmp/a%20b\r\n")}, "application/x-huge")
	wlPump(t, a, "offer", func() bool { return len(a.ClipboardTypes()) == 4 })
	if got := a.ClipboardTypes(); !slices.Equal(got, []string{MimeText, MimeHTML, MimeURIList, "application/x-huge"}) {
		t.Errorf("offered types %v", got)
	}
	if d, ok := a.ClipboardData(MimeHTML); !ok || string(d) != "<i>x</i>" {
		t.Errorf("html %q %v", d, ok)
	}
	if d, ok := a.ClipboardData(MimeText); !ok || string(d) != "x" {
		t.Errorf("text %q %v", d, ok)
	}
	if d, ok := a.ClipboardData(MimeURIList); !ok || string(d) != "file:///tmp/a%20b\r\n" {
		t.Errorf("uri-list %q %v", d, ok)
	}
	if _, ok := a.ClipboardData(MimePNG); ok {
		t.Error("PNG read though not offered")
	}
	// An endless offer is refused after maxReceive, not read to the end.
	start := time.Now()
	if d, ok := a.ClipboardData("application/x-huge"); ok || d != nil {
		t.Errorf("endless offer read: %d bytes, %v", len(d), ok)
	}
	if el := time.Since(start); el > 5*time.Second {
		t.Errorf("refusing the endless offer took %v", el)
	}

	// Text only through SetClipboard: the rich data is gone.
	w.SetClipboard("plain")
	if got := a.ClipboardTypes(); !slices.Equal(got, []string{MimeText}) {
		t.Errorf("types after SetClipboard %v", got)
	}
	if _, ok := a.ClipboardData(MimeHTML); ok {
		t.Error("HTML still there after SetClipboard")
	}
}
