//go:build linux

package wayland

import (
	"bytes"
	"encoding/binary"
	"image"
	"net"
	"os"
	"syscall"
	"testing"
)

// readShmReq reads one request from the server end of the socket, with any
// file descriptors sent alongside it.
func readShmReq(t *testing.T, srv *net.UnixConn, buf *[]byte, fds *[]int) (id uint32, op uint16, body []byte) {
	t.Helper()
	for len(*buf) < 8 || len(*buf) < int(binary.LittleEndian.Uint32((*buf)[4:])>>16) {
		b, oob := make([]byte, 4096), make([]byte, 256)
		n, oobn, _, _, err := srv.ReadMsgUnix(b, oob)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		*buf = append(*buf, b[:n]...)
		if oobn > 0 {
			msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range msgs {
				r, err := syscall.ParseUnixRights(&m)
				if err != nil {
					t.Fatal(err)
				}
				*fds = append(*fds, r...)
			}
		}
	}
	b := *buf
	id = binary.LittleEndian.Uint32(b)
	w := binary.LittleEndian.Uint32(b[4:])
	size := int(w >> 16)
	body = bytes.Clone(b[8:size])
	*buf = b[size:]
	return id, uint16(w), body
}

func words(b []byte) []uint32 {
	var out []uint32
	for len(b) >= 4 {
		out = append(out, binary.LittleEndian.Uint32(b))
		b = b[4:]
	}
	return out
}

func TestShmImageAndCursor(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	d := NewConn(fileConn(t, fds[0]))
	srv := fileConn(t, fds[1])
	defer srv.Close()
	defer d.Conn().Close()
	c := d.Conn()
	shm := &Shm{}
	c.Register(&shm.Proxy, shm)
	ptr := &Pointer{}
	c.Register(&ptr.Proxy, ptr)

	// A 3x2 image at an offset origin, premultiplied.
	img := image.NewRGBA(image.Rect(10, 20, 13, 22))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	si, err := NewShmImage(shm, img)
	if err != nil {
		t.Fatal(err)
	}
	var buf []byte
	var rfds []int
	t.Cleanup(func() {
		for _, fd := range rfds[1:] { // rfds[0] is closed through f below
			syscall.Close(fd)
		}
	})
	id, op, body := readShmReq(t, srv, &buf, &rfds)
	w := words(body)
	if id != shm.id || op != 0 || len(w) != 2 || w[1] != 3*4*2 || len(rfds) != 1 {
		t.Fatalf("create_pool: id %d op %d args %v fds %v", id, op, w, rfds)
	}
	pool := w[0]
	f := os.NewFile(uintptr(rfds[0]), "pool")
	defer f.Close()
	got := make([]byte, 24)
	if _, err := f.ReadAt(got, 0); err != nil {
		t.Fatal(err)
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 3; x++ {
			s := img.Pix[img.PixOffset(10+x, 20+y):]
			p := got[(y*3+x)*4:]
			if p[0] != s[2] || p[1] != s[1] || p[2] != s[0] || p[3] != s[3] {
				t.Errorf("pixel %d,%d = %x, want BGRA of %x", x, y, p[:4], s[:4])
			}
		}
	}
	id, op, body = readShmReq(t, srv, &buf, &rfds)
	if w := words(body); id != pool || op != 0 || len(w) != 6 || w[0] != si.Buffer.id ||
		w[1] != 0 || w[2] != 3 || w[3] != 2 || w[4] != 12 || w[5] != FormatARGB8888 {
		t.Fatalf("create_buffer: id %d op %d args %v", id, op, w)
	}
	if id, op, _ = readShmReq(t, srv, &buf, &rfds); id != pool || op != 1 {
		t.Fatalf("pool destroy: id %d op %d", id, op)
	}
	if si.Width != 3 || si.Height != 2 {
		t.Errorf("size %dx%d", si.Width, si.Height)
	}

	// SetCursorImage cases use a 4x2 image, a multiple of scale 2.
	img4, err := NewShmImage(shm, image.NewRGBA(image.Rect(0, 0, 4, 2)))
	if err != nil {
		t.Fatal(err)
	}
	for range 3 { // create_pool, create_buffer, pool destroy
		readShmReq(t, srv, &buf, &rfds)
	}

	type req struct {
		id   uint32
		op   uint16
		args []uint32
	}
	expect := func(name string, want ...req) {
		t.Helper()
		for _, r := range want {
			id, op, body := readShmReq(t, srv, &buf, &rfds)
			if w := words(body); id != r.id || op != r.op || !equalWords(w, r.args) {
				t.Errorf("%s: got %d/%d %v, want %d/%d %v", name, id, op, w, r.id, r.op, r.args)
			}
		}
	}
	for _, c2 := range []struct {
		ver   uint32
		scale int32
		hot   image.Point
		want  func(s uint32) []req
	}{
		{4, 2, image.Pt(5, 3), func(s uint32) []req {
			return []req{{s, 8, []uint32{2}}, {s, 1, []uint32{img4.Buffer.id, 0, 0}}, {s, 9, []uint32{0, 0, 4, 2}},
				{s, 6, nil}, {ptr.id, 0, []uint32{77, s, 2, 1}}}
		}},
		{3, 2, image.Pt(1, 1), func(s uint32) []req { // damage in surface units
			return []req{{s, 8, []uint32{2}}, {s, 1, []uint32{img4.Buffer.id, 0, 0}}, {s, 2, []uint32{0, 0, 2, 1}},
				{s, 6, nil}, {ptr.id, 0, []uint32{77, s, 0, 0}}}
		}},
		{3, 1, image.Pt(1, 1), func(s uint32) []req {
			return []req{{s, 8, []uint32{1}}, {s, 1, []uint32{img4.Buffer.id, 0, 0}}, {s, 2, []uint32{0, 0, 4, 2}},
				{s, 6, nil}, {ptr.id, 0, []uint32{77, s, 1, 1}}}
		}},
		{1, 2, image.Pt(2, 2), func(s uint32) []req { // no buffer scale: shown at 1
			return []req{{s, 1, []uint32{img4.Buffer.id, 0, 0}}, {s, 2, []uint32{0, 0, 4, 2}},
				{s, 6, nil}, {ptr.id, 0, []uint32{77, s, 2, 2}}}
		}},
	} {
		s := &Surface{}
		c.Register(&s.Proxy, s)
		s.ver = c2.ver
		if err := ptr.SetCursorImage(77, s, img4, c2.scale, c2.hot); err != nil {
			t.Fatal(err)
		}
		expect("SetCursorImage", c2.want(s.id)...)
	}

	// A 3x2 image at scale 2 would be invalid_size: refused, nothing sent.
	// At scale 1, or on a v1 surface (no buffer scale), it is fine.
	for _, ver := range []uint32{3, 4, 6} {
		s := &Surface{}
		c.Register(&s.Proxy, s)
		s.ver = ver
		if err := ptr.SetCursorImage(77, s, si, 2, image.Pt(0, 0)); err == nil {
			t.Errorf("v%d: 3x2 image at scale 2 accepted", ver)
		}
	}
	s1 := &Surface{}
	c.Register(&s1.Proxy, s1)
	s1.ver = 1
	if err := ptr.SetCursorImage(77, s1, si, 2, image.Pt(0, 0)); err != nil {
		t.Errorf("v1 surface, scale 2: %v", err)
	}
	expect("SetCursorImage v1 3x2", req{s1.id, 1, []uint32{si.Buffer.id, 0, 0}}, req{s1.id, 2, []uint32{0, 0, 3, 2}},
		req{s1.id, 6, nil}, req{ptr.id, 0, []uint32{77, s1.id, 0, 0}})

	if err := img4.Destroy(); err != nil {
		t.Fatal(err)
	}
	expect("buffer destroy", req{img4.Buffer.id, 0, nil})
	if err := si.Destroy(); err != nil {
		t.Fatal(err)
	}
	expect("buffer destroy", req{si.Buffer.id, 0, nil})

	// A second Destroy does nothing: it sends no second wl_buffer.destroy
	// and closes no fd (an earlier version closed the memfd's number
	// again, which by then could belong to someone else).
	var p [2]int
	if err := syscall.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(p[0]); syscall.Close(p[1]) })
	if err := si.Destroy(); err != nil {
		t.Errorf("second Destroy: %v", err)
	}
	if err := img4.Destroy(); err != nil {
		t.Errorf("second Destroy: %v", err)
	}
	for _, fd := range p {
		var st syscall.Stat_t
		if err := syscall.Fstat(fd, &st); err != nil {
			t.Errorf("pipe fd %d after second Destroy: %v", fd, err)
		}
	}
	if err := s1.Commit(); err != nil { // marker: must be the next request
		t.Fatal(err)
	}
	expect("after second Destroy", req{s1.id, 6, nil})

	if _, err := NewShmImage(shm, image.NewRGBA(image.Rect(0, 0, 0, 4))); err == nil {
		t.Error("empty image accepted")
	}
}

// TestShmImageMalformed checks that an *image.RGBA whose Rect does not
// match its Pix or Stride is refused with an error before anything is
// sent, rather than wrapping the size on 32-bit systems (a size-0 pool
// for a 1<<30-wide buffer) or panicking. Run it with GOARCH=386 too.
func TestShmImageMalformed(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	d := NewConn(fileConn(t, fds[0]))
	srv := fileConn(t, fds[1])
	defer srv.Close()
	defer d.Conn().Close()
	c := d.Conn()
	shm := &Shm{}
	c.Register(&shm.Proxy, shm)

	for _, tc := range []struct {
		name string
		img  *image.RGBA
	}{
		{"1<<30 x 1, no Pix", &image.RGBA{Rect: image.Rect(0, 0, 1<<30, 1)}},
		{"1<<29 x 2, no Pix", &image.RGBA{Rect: image.Rect(0, 0, 1<<29, 2)}},
		{"1<<28 x 2, no Pix", &image.RGBA{Rect: image.Rect(0, 0, 1<<28, 2)}},
		{"over 2 GiB", &image.RGBA{Rect: image.Rect(0, 0, 1<<15, 1<<14)}},
		{"short Pix", &image.RGBA{Pix: make([]byte, 60), Stride: 16, Rect: image.Rect(0, 0, 4, 4)}},
		{"stride below width", &image.RGBA{Pix: make([]byte, 64), Stride: 8, Rect: image.Rect(0, 0, 4, 4)}},
		{"huge stride", &image.RGBA{Pix: make([]byte, 64), Stride: 1 << 30, Rect: image.Rect(0, 0, 4, 4)}},
		{"offset Rect, short Pix", &image.RGBA{Pix: make([]byte, 16), Stride: 16, Rect: image.Rect(5, 5, 9, 7)}},
	} {
		if si, err := NewShmImage(shm, tc.img); err == nil {
			t.Errorf("%s: accepted as %dx%d", tc.name, si.Width, si.Height)
		}
	}

	// Nothing was sent: the next request on the wire is the marker.
	s := &Surface{}
	c.Register(&s.Proxy, s)
	if err := s.Commit(); err != nil {
		t.Fatal(err)
	}
	var buf []byte
	var rfds []int
	if id, op, _ := readShmReq(t, srv, &buf, &rfds); id != s.id || op != 6 || len(rfds) != 0 {
		t.Errorf("first request: id %d op %d fds %v, want the marker commit", id, op, rfds)
	}
}

func equalWords(a, b []uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
