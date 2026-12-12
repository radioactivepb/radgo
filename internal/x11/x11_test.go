package x11

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestParseDisplay(t *testing.T) {
	for _, c := range []struct {
		in    string
		want  Display
		local bool
		tcp   string
	}{
		{":0", Display{Number: 0}, true, "localhost:6000"},
		{":1.2", Display{Number: 1, Screen: 2}, true, "localhost:6001"},
		{"unix:3", Display{Protocol: "unix", Number: 3}, true, "localhost:6003"},
		{"host.example:10.0", Display{Host: "host.example", Number: 10}, false, "host.example:6010"},
		{"tcp/localhost:5", Display{Protocol: "tcp", Host: "localhost", Number: 5}, false, "localhost:6005"},
		{"[::1]:2", Display{Host: "::1", Number: 2}, false, "[::1]:6002"},
		{"/tmp/launch/org.xquartz:0", Display{Protocol: "unix", Path: "/tmp/launch/org.xquartz:0"}, true, "localhost:6000"},
	} {
		d, err := ParseDisplay(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if d != c.want || d.Local() != c.local || d.TCPAddr() != c.tcp {
			t.Errorf("%q = %+v local %v tcp %s", c.in, d, d.Local(), d.TCPAddr())
		}
	}
	for _, bad := range []string{"", "0", ":x", ":-1", "host::0", ":0.y", "unix/host:0"} {
		if _, err := ParseDisplay(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	d, _ := ParseDisplay(":7")
	if p := d.SocketPaths(); len(p) != 2 || p[0] != "/tmp/.X11-unix/X7" || p[1] != "@/tmp/.X11-unix/X7" {
		t.Errorf("socket paths %v", p)
	}
}

func xauthRecord(family uint16, fields ...string) []byte {
	var b []byte
	b = binary.BigEndian.AppendUint16(b, family)
	for _, f := range fields {
		b = binary.BigEndian.AppendUint16(b, uint16(len(f)))
		b = append(b, f...)
	}
	return b
}

func TestXauthority(t *testing.T) {
	var file []byte
	file = append(file, xauthRecord(FamilyLocal, "otherhost", "0", "MIT-MAGIC-COOKIE-1", "other")...)
	file = append(file, xauthRecord(FamilyLocal, "myhost", "1", "MIT-MAGIC-COOKIE-1", "one")...)
	file = append(file, xauthRecord(FamilyLocal, "myhost", "0", "XDM-AUTHORIZATION-1", "xdm")...)
	file = append(file, xauthRecord(FamilyLocal, "myhost", "0", "MIT-MAGIC-COOKIE-1", "zero")...)
	file = append(file, xauthRecord(FamilyInternet, "\x0a\x00\x00\x01", "", "MIT-MAGIC-COOKIE-1", "net")...)
	file = append(file, xauthRecord(FamilyWild, "", "9", "MIT-MAGIC-COOKIE-1", "wild")...)
	es, err := ParseXauthority(file)
	if err != nil || len(es) != 6 {
		t.Fatalf("parsed %d entries, %v", len(es), err)
	}
	for _, c := range []struct {
		family uint16
		addr   string
		n      int
		want   string
	}{
		{FamilyLocal, "myhost", 0, "zero"},
		{FamilyLocal, "myhost", 1, "one"},
		{FamilyLocal, "myhost", 9, "wild"},
		{FamilyInternet, "\x0a\x00\x00\x01", 4, "net"}, // empty number matches any
		{FamilyLocal, "nohost", 3, ""},
	} {
		name, data, ok := FindAuth(es, c.family, []byte(c.addr), c.n)
		if string(data) != c.want || ok != (c.want != "") || (ok && name != "MIT-MAGIC-COOKIE-1") {
			t.Errorf("FindAuth(%d, %q, %d) = %q %q %v", c.family, c.addr, c.n, name, data, ok)
		}
	}
	if _, err := ParseXauthority(file[:len(file)-2]); err == nil {
		t.Error("truncated file parsed")
	}
}

func TestFrame(t *testing.T) {
	body := make(enc, 8)
	req, ok := frame(9, 7, body, 100, false)
	if !ok || !bytes.Equal(req[:4], []byte{9, 7, 3, 0}) || len(req) != 12 {
		t.Fatalf("plain frame % x", req)
	}
	if _, ok := frame(9, 7, body, 2, false); ok {
		t.Error("over-long request accepted")
	}
	big := make(enc, 4*0x10000)
	if _, ok := frame(1, 0, big, 1<<20, false); ok {
		t.Error("big request without BIG-REQUESTS accepted")
	}
	req, ok = frame(1, 2, big, 1<<20, true)
	if !ok || req[2] != 0 || req[3] != 0 || le.Uint32(req[4:]) != 0x10000+2 || len(req) != 8+len(big) {
		t.Fatalf("big frame header % x len %d", req[:8], len(req))
	}
}

func TestEncoding(t *testing.T) {
	var e enc
	e.bytes([]byte("abcde"))
	if len(e) != 8 {
		t.Errorf("padded length %d", len(e))
	}
	e = e[:0]
	// Values go out in mask-bit order whatever order they are given in.
	Values{{CWEventMask, 3}, {CWBackPixel, 1}, {CWBitGravity, 2}}.encode(&e, false)
	want := []uint32{CWEventMask | CWBackPixel | CWBitGravity, 1, 2, 3}
	for i, w := range want {
		if got := le.Uint32(e[4*i:]); got != w {
			t.Errorf("value %d = %#x, want %#x", i, got, w)
		}
	}
	e = e[:0]
	Values{{ConfigHeight, 5}, {ConfigWidth, 4}}.encode(&e, true)
	if !bytes.Equal(e, []byte{12, 0, 0, 0, 4, 0, 0, 0, 5, 0, 0, 0}) {
		t.Errorf("16-bit mask values % x", e)
	}
	cm := ClientMessage(0x1234, 99, 1, 2)
	if cm[0] != EvClientMessage || cm[1] != 32 || le.Uint32(cm[4:]) != 0x1234 || le.Uint32(cm[8:]) != 99 || le.Uint32(cm[16:]) != 2 {
		t.Errorf("client message % x", cm)
	}
	d := DecodeClientMessage(cm[:])
	if d.Window != 0x1234 || d.Type != 99 || d.Data[0] != 1 || d.Data[1] != 2 {
		t.Errorf("decoded %+v", d)
	}
}

func TestWidenSeq(t *testing.T) {
	for _, c := range []struct {
		last uint64
		s    uint16
		want uint64
	}{
		{10, 10, 10}, {10, 7, 7}, {0x10005, 0xfffe, 0xfffe}, {0x10005, 0x0003, 0x10003}, {3, 5, 0},
	} {
		if got := widenSeq(c.last, c.s); got != c.want {
			t.Errorf("widenSeq(%#x, %#x) = %#x, want %#x", c.last, c.s, got, c.want)
		}
	}
	reply := make([]byte, 32)
	reply[0] = 1
	le.PutUint32(reply[4:], 3)
	if n, ok := packetLen(reply); n != 44 || !ok {
		t.Error("reply length")
	}
	if n, ok := packetLen([]byte{EvExpose, 31: 0}); n != 32 || !ok {
		t.Error("event length")
	}
	for _, units := range []uint32{(maxPacket-32)/4 + 1, 0x7fffffff, 0xffffffff} {
		le.PutUint32(reply[4:], units)
		if _, ok := packetLen(reply); ok {
			t.Errorf("length of %#x units accepted", units)
		}
	}
}

// setupReply builds a minimal success setup: one screen with one 24-bit
// TrueColor visual.
func setupReply() []byte {
	var b enc
	b.u32(11)         // release
	b.u32(0x00400000) // id base
	b.u32(0x001fffff) // id mask
	b.u32(0)          // motion buffer
	vendor := "Test"
	b.u16(uint16(len(vendor)))
	b.u16(0xffff) // max request length
	b.u8(1)       // screens
	b.u8(1)       // formats
	b.u8(0)       // LSBFirst
	b.u8(0)
	b.u8(32)
	b.u8(32)
	b.u8(8)   // min keycode
	b.u8(255) // max keycode
	b.pad(4)
	b.bytes([]byte(vendor))
	b.u8(24) // format: depth 24, 32 bpp, pad 32
	b.u8(32)
	b.u8(32)
	b.pad(5)
	b.u32(0x100) // root
	b.u32(0x20)  // colormap
	b.u32(0xffffff)
	b.u32(0)
	b.u32(0)
	b.u16(1024)
	b.u16(768)
	b.u16(270)
	b.u16(203)
	b.u16(1)
	b.u16(1)
	b.u32(0x21) // root visual
	b.u8(0)
	b.u8(0)
	b.u8(24) // root depth
	b.u8(1)  // depths
	b.u8(24)
	b.u8(0)
	b.u16(1) // visuals
	b.pad(4)
	b.u32(0x21)
	b.u8(4)
	b.u8(8)
	b.u16(256)
	b.u32(0xff0000)
	b.u32(0xff00)
	b.u32(0xff)
	b.pad(4)
	hdr := []byte{1, 0, 11, 0, 0, 0, 0, 0}
	le.PutUint16(hdr[6:], uint16(len(b)/4))
	return append(hdr, b...)
}

// fakeServer answers the setup, then hands requests to serve.
func fakeServer(t *testing.T, serve func(req []byte, seq uint16, w io.Writer)) *Conn {
	t.Helper()
	cl, sv := net.Pipe()
	t.Cleanup(func() { sv.Close() })
	go func() {
		hdr := make([]byte, 12)
		if _, err := io.ReadFull(sv, hdr); err != nil {
			return
		}
		n, d := int(le.Uint16(hdr[6:])), int(le.Uint16(hdr[8:]))
		rest := make([]byte, n+pad4(n)+d+pad4(d))
		io.ReadFull(sv, rest)
		if hdr[0] != 'l' || string(rest[:n]) != "MIT-MAGIC-COOKIE-1" || string(rest[n+pad4(n):][:d]) != "0123456789abcdef" {
			sv.Write([]byte{0, 3, 11, 0, 0, 0, 1, 0, 'b', 'a', 'd', 0})
			return
		}
		sv.Write(setupReply())
		var seq uint16
		for {
			h := make([]byte, 4)
			if _, err := io.ReadFull(sv, h); err != nil {
				return
			}
			units := int(le.Uint16(h[2:]))
			req := make([]byte, 4*units)
			copy(req, h)
			if _, err := io.ReadFull(sv, req[4:]); err != nil {
				return
			}
			seq++
			serve(req, seq, sv)
		}
	}()
	c, err := newConn(cl, Display{}, "MIT-MAGIC-COOKIE-1", []byte("0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestConnFake(t *testing.T) {
	c := fakeServer(t, func(req []byte, seq uint16, w io.Writer) {
		r := make([]byte, 32)
		le.PutUint16(r[2:], seq)
		switch req[0] {
		case opInternAtom:
			n := int(le.Uint16(req[4:]))
			name := string(req[8 : 8+n])
			if name == "BAD" {
				r[0], r[1] = 0, 5 // BadAtom error
				le.PutUint32(r[4:], 77)
				r[10] = opInternAtom
				w.Write(r)
				return
			}
			r[0] = 1
			le.PutUint32(r[8:], uint32(300+n))
			// An event before the reply must be queued, not lost.
			ev := make([]byte, 32)
			ev[0] = EvExpose
			le.PutUint32(ev[4:], 0x400001)
			w.Write(ev)
			w.Write(r)
		case opGetInputFocus:
			r[0] = 1
			w.Write(r)
		case opMapWindow:
			r[0], r[1] = 0, 3 // BadWindow, for nobody waiting
			w.Write(r)
		}
	})
	s := c.Setup
	if s.Vendor != "Test" || len(s.Screens) != 1 || c.Screen().Root != 0x100 || s.MinKeycode != 8 {
		t.Fatalf("setup %+v", s)
	}
	if v, ok := c.Screen().FindVisual(0x21); !ok || v.Depth != 24 || v.Class != 4 || v.RedMask != 0xff0000 {
		t.Fatalf("visual %+v %v", v, ok)
	}
	if id, _ := c.NewID(); id != 0x400001 {
		t.Errorf("first id %#x", id)
	}
	as, err := c.InternAtoms("A", "BB", "CCC")
	if err != nil || as[0] != 301 || as[1] != 302 || as[2] != 303 {
		t.Fatalf("atoms %v %v", as, err)
	}
	_, err = c.InternAtom("BAD", false)
	var xe *Error
	if !errors.As(err, &xe) || xe.Code != 5 || xe.BadValue != 77 {
		t.Fatalf("error %v", err)
	}
	if evs := c.Events(); len(evs) != 3 || Code(evs[0]) != EvExpose || DecodeExpose(evs[0]).Window != 0x400001 {
		t.Fatalf("queued events %d", len(evs))
	}
	c.MapWindow(1)
	f, _ := c.NewFence()
	for i := 0; i < 100 && !c.Done(f); i++ {
		c.Wait(10 * time.Millisecond)
	}
	if !c.Done(f) || c.AsyncErrors != 1 || c.LastAsync.Code != 3 {
		t.Fatalf("fence or async error: %d %v", c.AsyncErrors, c.LastAsync)
	}
	// Wake ends an indefinite wait.
	go func() { time.Sleep(10 * time.Millisecond); c.Wake() }()
	if err := c.Wait(-1); err != nil {
		t.Fatal(err)
	}
}

func TestBadCookie(t *testing.T) {
	cl, sv := net.Pipe()
	defer sv.Close()
	go func() {
		b := make([]byte, 12)
		io.ReadFull(sv, b)
		sv.Write([]byte{0, 3, 11, 0, 0, 0, 1, 0, 'b', 'a', 'd', 0})
	}()
	if _, err := newConn(cl, Display{}, "", nil); err == nil || !bytes.Contains([]byte(err.Error()), []byte("bad")) {
		t.Fatalf("err = %v", err)
	}
}

func TestPutImageRows(t *testing.T) {
	c := &Conn{maxUnits: 0xffff}
	rows := c.PutImageRows(1000)
	if rows <= 0 || 24+rows*4000 > 0xffff*4 {
		t.Fatalf("rows %d", rows)
	}
	c.maxUnits, c.big = 4<<20, true
	if c.PutImageRows(1000) <= rows {
		t.Error("BIG-REQUESTS did not raise the row count")
	}
}

func TestParseProperty(t *testing.T) {
	r := make([]byte, 40)
	r[0], r[1] = 1, 32
	le.PutUint32(r[8:], AtomAtom)
	le.PutUint32(r[16:], 2)
	le.PutUint32(r[32:], 7)
	le.PutUint32(r[36:], 9)
	p, err := parseProperty(r)
	if err != nil || p.Type != AtomAtom || len(p.Uint32s()) != 2 || p.Uint32s()[1] != 9 {
		t.Fatalf("%+v %v", p, err)
	}
	for _, n := range []uint32{3, 0x40000000, 0xffffffff} {
		le.PutUint32(r[16:], n)
		if _, err := parseProperty(r); err == nil {
			t.Errorf("length %#x parsed", n)
		}
	}
	le.PutUint32(r[16:], 1)
	r[1] = 12
	if _, err := parseProperty(r); err == nil {
		t.Error("format 12 parsed")
	}
}

// A reply whose length is past maxPacket ends the connection instead of
// being allocated.
func TestHugeReply(t *testing.T) {
	c := fakeServer(t, func(req []byte, seq uint16, w io.Writer) {
		r := make([]byte, 32)
		r[0] = 1
		le.PutUint16(r[2:], seq)
		le.PutUint32(r[4:], 0xfffffff0)
		w.Write(r)
	})
	var err error
	withTimeout(t, func() { _, err = c.InternAtom("X", false) })
	if err == nil || !strings.Contains(err.Error(), "limit") || c.Err() == nil {
		t.Fatalf("err = %v", err)
	}
}

// markServer answers InternAtom and GetInputFocus and ignores every other
// request, for tests that walk the sequence number to the sync mark.
func markServer(t *testing.T) *Conn {
	return fakeServer(t, func(req []byte, seq uint16, w io.Writer) {
		r := make([]byte, 32)
		le.PutUint16(r[2:], seq)
		switch req[0] {
		case opInternAtom, opGetInputFocus:
			r[0] = 1
			le.PutUint32(r[8:], 42)
			w.Write(r)
		}
	})
}

// toMark sends void requests until the next request is number 0xff00,
// where the connection syncs to keep 16-bit sequence numbers widenable.
func toMark(t *testing.T, c *Conn) {
	t.Helper()
	const opNoOperation = 127
	for c.seq+1 < 0xff00 {
		if _, err := c.send(opNoOperation, 0, nil); err != nil {
			t.Fatal(err)
		}
	}
}

// withTimeout fails the test if f does not return in time.
func withTimeout(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
	}
}

// A request with a reply that lands on the sync mark must get its reply.
func TestReplyOnSyncMark(t *testing.T) {
	c := markServer(t)
	toMark(t, c)
	var a uint32
	var err error
	withTimeout(t, func() { a, err = c.InternAtom("X", false) })
	if err != nil || a != 42 {
		t.Fatalf("atom %d %v", a, err)
	}
}

// A fence that lands on the sync mark must still report done.
func TestFenceOnSyncMark(t *testing.T) {
	c := markServer(t)
	toMark(t, c)
	f, err := c.NewFence()
	if err != nil {
		t.Fatal(err)
	}
	done := false
	withTimeout(t, func() {
		for i := 0; i < 200 && !done; i++ {
			c.Wait(10 * time.Millisecond)
			done = c.Done(f)
		}
	})
	if !done {
		t.Fatal("fence on the sync mark never done")
	}
}
