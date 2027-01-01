//go:build unix && !darwin

package sound

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// fakePulse is a server as small as the client allows. It answers from
// its own notes of the protocol, not from the code under test, except
// that it builds packets with paWriter and reads them with paReader.
type fakePulse struct {
	t  *testing.T
	l  net.Listener
	mu sync.Mutex

	version   uint32
	authError bool
	sinks     []string
	def       string
	missing   uint32 // bytes asked for at the start
	log       []string
	conns     []*fakePulseConn
}

type fakePulseConn struct {
	s        *fakePulse
	c        net.Conn
	wmu      sync.Mutex
	corked   bool
	data     []byte
	client   map[string]string
	drain    uint32
	draining bool
	mask     uint32
}

func startFakePulse(t *testing.T) *fakePulse {
	t.Helper()
	dir, err := os.MkdirTemp("", "snd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "native")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	t.Setenv("PULSE_SERVER", "unix:"+path)
	t.Setenv("HOME", dir)
	s := &fakePulse{t: t, l: l, version: 35, sinks: []string{"one", "two"}, def: "two", missing: 38400}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			fc := &fakePulseConn{s: s, c: c}
			s.mu.Lock()
			s.conns = append(s.conns, fc)
			s.mu.Unlock()
			go fc.serve()
		}
	}()
	return s
}

func (c *fakePulseConn) packet(body []byte) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	h := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	h = append(h, 0xFF, 0xFF, 0xFF, 0xFF)
	h = append(h, make([]byte, 12)...)
	c.c.Write(append(h, body...))
}

func (c *fakePulseConn) reply(tag uint32, f func(w *paWriter)) {
	var w paWriter
	w.u32(2)
	w.u32(tag)
	if f != nil {
		f(&w)
	}
	c.packet(w.b)
}

func (c *fakePulseConn) event(cmd uint32, f func(w *paWriter)) {
	var w paWriter
	w.u32(cmd)
	w.u32(0xFFFFFFFF)
	f(&w)
	c.packet(w.b)
}

func (w *paWriter) raw64(tag byte, v uint64) {
	w.b = append(w.b, tag)
	w.b = binary.BigEndian.AppendUint64(w.b, v)
}

func fakeSink(w *paWriter, name string) { fakeSinkAt(w, 7, name) }

func fakeSinkAt(w *paWriter, index uint32, name string) {
	w.u32(index)
	w.str(name)
	w.str("Sink " + name)
	w.sampleSpec(3, 2, 44100)
	w.channelMap([]byte{1, 2})
	w.u32(0xFFFFFFFF)
	w.volume(2)
	w.bools(false)
	w.u32(1)
	w.str(name + ".monitor")
	w.raw64('U', 0)
	w.str("driver")
	w.u32(0)
	w.proplist("a", "b", "device.class", "sound")
	w.raw64('U', 0)
	w.b = append(w.b, 'V', 0, 1, 0, 0)
	w.u32(0)
	w.u32(65537)
	w.u32(0xFFFFFFFF)
	w.u32(1) // a port
	w.str("port")
	w.str("Port")
	w.u32(0)
	w.u32(2)
	w.str("port")
	w.u8(1) // a format
	w.b = append(w.b, 'f')
	w.u8(1)
	w.proplist()
}

func (c *fakePulseConn) serve() {
	s := c.s
	for {
		var h [20]byte
		if _, err := io.ReadFull(c.c, h[:]); err != nil {
			return
		}
		body := make([]byte, binary.BigEndian.Uint32(h[:]))
		if _, err := io.ReadFull(c.c, body); err != nil {
			return
		}
		if ch := binary.BigEndian.Uint32(h[4:]); ch != 0xFFFFFFFF {
			s.mu.Lock()
			if ch != 3 {
				s.t.Errorf("samples for channel %d", ch)
			}
			c.data = append(c.data, body...)
			s.mu.Unlock()
			continue
		}
		r := &paReader{b: body}
		cmd, tag := r.u32(), r.u32()
		s.mu.Lock()
		note := func(what string) { s.log = append(s.log, what) }
		switch cmd {
		case 8:
			v := r.u32()
			r.tag('x')
			if n := r.raw32(); n != 256 || len(r.b) != 256 || v != 32 {
				s.t.Errorf("login: version %d, %d bytes of cookie", v, n)
			}
			if s.authError {
				var w paWriter
				w.u32(0)
				w.u32(tag)
				w.u32(1)
				c.packet(w.b)
			} else {
				c.reply(tag, func(w *paWriter) { w.u32(s.version | 0x80000000) })
			}
		case 9:
			note("name")
			c.client = map[string]string{}
			r.tag('P')
			for r.err == nil && r.b[0] == 't' {
				k := r.str()
				n := r.u32()
				r.tag('x')
				r.raw32()
				c.client[k] = strings.TrimSuffix(string(r.take(int(n))), "\x00")
			}
			c.reply(tag, func(w *paWriter) { w.u32(5) })
		case 20:
			c.reply(tag, func(w *paWriter) {
				for range 4 {
					w.str("x")
				}
				w.sampleSpec(5, 2, 48000)
				w.str(s.def)
				w.null()
				w.u32(1)
				w.channelMap([]byte{1, 2})
			})
		case 22:
			c.reply(tag, func(w *paWriter) {
				for _, n := range s.sinks {
					fakeSink(w, n)
				}
			})
		case 3:
			format, chans, rate := r.sampleSpec()
			if format != 5 || chans != 2 || rate != 48000 {
				s.t.Errorf("format %d %d %d", format, chans, rate)
			}
			r.channelMap()
			if r.u32() != 0xFFFFFFFF {
				s.t.Error("sink index set")
			}
			note("create " + r.str())
			r.u32()
			c.corked = r.boolean()
			c.reply(tag, func(w *paWriter) { w.u32(3); w.u32(9); w.u32(s.missing) })
		case 41:
			r.u32()
			c.corked = r.boolean()
			note(map[bool]string{true: "cork", false: "uncork"}[c.corked])
			c.reply(tag, nil)
		case 42:
			note("flush")
			c.reply(tag, nil)
		case 12:
			note("drain")
			c.drain, c.draining = tag, true
		case 14:
			n := uint64(len(c.data))
			c.reply(tag, func(w *paWriter) {
				w.raw64('U', 10000) // 480 frames behind
				w.raw64('U', 0)
				w.bools(!c.corked)
				w.timeval(0, 0)
				w.timeval(0, 0)
				w.raw64('r', n)
				w.raw64('r', n/2)
			})
		case 35:
			c.mask = r.u32()
			c.reply(tag, nil)
		default:
			s.t.Errorf("command %d", cmd)
		}
		if r.err != nil {
			s.t.Errorf("command %d: %v", cmd, r.err)
		}
		s.mu.Unlock()
	}
}

func (s *fakePulse) conn(i int) *fakePulseConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.conns) {
		return nil
	}
	return s.conns[i]
}

func (s *fakePulse) logged(what string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.log, what)
}

func TestPulseStream(t *testing.T) {
	srv := startFakePulse(t)
	s, err := Open(ctx10(t), stereo, &Options{Name: "My Player"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := srv.conn(0)
	src := make([]float32, 2*4000)
	for i := range src {
		src[i] = float32(i%2000)/2000 - 0.5
	}
	write(t, s, src)
	eventually(t, "a start", func() bool { return srv.logged("uncork") })
	got := func() int { srv.mu.Lock(); defer srv.mu.Unlock(); return len(c.data) }
	eventually(t, "all samples", func() bool { return got() == 4*len(src) })
	srv.mu.Lock()
	for i, v := range src {
		if x := math.Float32frombits(binary.LittleEndian.Uint32(c.data[4*i:])); x != v {
			t.Fatalf("sample %d is %v, want %v", i, x, v)
		}
	}
	if c.client["application.name"] != "My Player" {
		t.Errorf("client: %v", c.client)
	}
	srv.mu.Unlock()

	// 800 more fill what the server wanted; the next waits for a request.
	done := make(chan error, 1)
	go func() { _, err := s.Write(make([]float32, 2*1000)); done <- err }()
	eventually(t, "a full buffer", func() bool { return got() == 38400 })
	select {
	case err := <-done:
		t.Fatalf("more written than asked for: %v", err)
	case <-time.After(10 * time.Millisecond):
	}
	c.event(61, func(w *paWriter) { w.u32(3); w.u32(1600 + 7) }) // not whole frames
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	eventually(t, "the rest", func() bool { return got() == 40000 })

	// Of an underflow counts only one that played something.
	c.event(63, func(w *paWriter) { w.u32(3); w.raw64('r', 0) })
	c.event(63, func(w *paWriter) { w.u32(3); w.raw64('r', 40000) })
	eventually(t, "an underrun", func() bool { return s.Underruns() > 0 })
	if s.Underruns() != 1 {
		t.Errorf("%d underruns", s.Underruns())
	}

	go func() { done <- s.Drain(ctx10(t)) }()
	eventually(t, "a drain", func() bool { return srv.logged("drain") })
	c.reply(c.drain, nil)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if s.Position() != 5000 {
		t.Errorf("position %d", s.Position())
	}
	eventually(t, "a flush after the drain", func() bool { return srv.logged("flush") })
}

func TestPulsePosition(t *testing.T) {
	startFakePulse(t)
	s, err := Open(ctx10(t), stereo, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// This server says of everything it got that half is in its buffer
	// and 480 frames more are on their way to the ear. What has passed
	// since it said so is taken off.
	start := time.Now()
	write(t, s, make([]float32, 2*4000))
	eventually(t, "a timing", func() bool { return s.Queued() < 4000 })
	pos := s.Position()
	most := int64(4000-2000-480) + int64(frames(time.Since(start), 48000)) + 48
	if pos < 1 || pos > most {
		t.Errorf("position %d, at most %d is possible", pos, most)
	}
	if later := s.Position(); later < pos {
		t.Errorf("position went back from %d to %d", pos, later)
	}
}

func TestPulseLoss(t *testing.T) {
	srv := startFakePulse(t)
	s, err := Open(ctx10(t), stereo, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	write(t, s, make([]float32, 2*3000))
	srv.conn(0).event(64, func(w *paWriter) { w.u32(3) }) // the stream is killed
	eventually(t, "the loss", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.ev.err() != nil })
	write(t, s, make([]float32, 2*100))
	srv.conn(1).c.Close() // the server restarts
	eventually(t, "the loss", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.ev.err() != nil })
	write(t, s, make([]float32, 2*100))
	if srv.conn(2) == nil {
		t.Error("not opened again")
	}
}

func TestPulseDevices(t *testing.T) {
	srv := startFakePulse(t)
	d, err := Devices(ctx10(t))
	want := []Device{{"two", "Sink two", true, 44100, 2}, {"one", "Sink one", false, 44100, 2}}
	if err != nil || !slices.Equal(d, want) {
		t.Errorf("%+v, %v", d, err)
	}
	if _, err := Open(ctx10(t), stereo, &Options{Device: "three"}); !errors.Is(err, ErrNoDevice) {
		t.Errorf("unknown device: %v", err)
	}
	s, err := Open(ctx10(t), stereo, &Options{Device: "one"})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if !srv.logged("create one") {
		t.Errorf("log %q", srv.log)
	}

	ctx, cancel := context.WithCancel(ctx10(t))
	seen := make(chan []Device, 9)
	res := make(chan error, 1)
	go func() { res <- WatchDevices(ctx, func(d []Device) { seen <- d }) }()
	if d := <-seen; !slices.Equal(d, want) {
		t.Errorf("%+v", d)
	}
	event := func() {
		srv.mu.Lock()
		c := srv.conns[len(srv.conns)-1]
		srv.mu.Unlock()
		c.event(66, func(w *paWriter) { w.u32(0x10); w.u32(7) })
	}
	event() // no change
	srv.mu.Lock()
	srv.def = "one"
	srv.mu.Unlock()
	event()
	if d := <-seen; len(d) != 2 || d[0].ID != "one" {
		t.Errorf("%+v", d)
	}
	cancel()
	if err := <-res; !errors.Is(err, context.Canceled) || len(seen) != 0 {
		t.Errorf("%v, %d more lists", err, len(seen))
	}
}

func TestPulseRefusals(t *testing.T) {
	srv := startFakePulse(t)
	srv.mu.Lock()
	srv.authError = true
	srv.mu.Unlock()
	_, err := Open(ctx10(t), stereo, nil)
	if !errors.Is(err, ErrNoDevice) || !strings.Contains(err.Error(), "access denied") {
		t.Errorf("refused login: %v", err)
	}
	srv.mu.Lock()
	srv.authError, srv.version = false, 12
	srv.mu.Unlock()
	if _, err = Open(ctx10(t), stereo, nil); !errors.Is(err, ErrNoDevice) {
		t.Errorf("old server: %v", err)
	}
	t.Setenv("PULSE_SERVER", "unix:/nonexistent/native")
	if _, err = Open(ctx10(t), stereo, nil); !errors.Is(err, ErrNoDevice) {
		t.Errorf("no server: %v", err)
	}
	if _, err = Devices(ctx10(t)); !errors.Is(err, ErrNoDevice) {
		t.Errorf("no server: %v", err)
	}

	// A server that never answers: ctx ends the wait.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv("PULSE_SERVER", "tcp:"+l.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err = Open(ctx, stereo, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("silent server: %v", err)
	}
}

func TestPulseAddresses(t *testing.T) {
	env := func(kv ...string) func(string) string {
		return func(k string) string {
			for i := 0; i < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}
	}
	for _, tc := range []struct {
		env  func(string) string
		want []paAddress
	}{
		{env("PULSE_SERVER", "unix:/a/b"), []paAddress{{"unix", "/a/b"}}},
		{env("PULSE_SERVER", "{0123}unix:/a /c {x"), []paAddress{{"unix", "/a"}, {"unix", "/c"}}},
		{env("PULSE_SERVER", "tcp:host:99 tcp6:[::1] host 10.0.0.1 tcp4:h"), []paAddress{{"tcp", "host:99"},
			{"tcp6", "[::1]:4713"}, {"tcp", "host:4713"}, {"tcp", "10.0.0.1:4713"}, {"tcp4", "h:4713"}}},
		{env("PULSE_SERVER", " tcp: "), nil},
		{env("XDG_RUNTIME_DIR", "/run/user/7", "PULSE_RUNTIME_PATH", "/p"), []paAddress{{"unix", "/p/native"},
			{"unix", "/run/user/7/pulse/native"}, {"unix", "/run/pulse/native"}, {"unix", "/var/run/pulse/native"}}},
	} {
		if got := paAddresses(tc.env, 7); !slices.Equal(got, tc.want) {
			t.Errorf("%v, want %v", got, tc.want)
		}
	}
}

func TestPulseCookie(t *testing.T) {
	dir := t.TempDir()
	good := bytes.Repeat([]byte{7}, paCookieLen)
	os.WriteFile(filepath.Join(dir, ".pulse-cookie"), good, 0o600)
	os.WriteFile(filepath.Join(dir, "short"), good[:9], 0o600)
	env := map[string]string{"HOME": dir, "PULSE_COOKIE": filepath.Join(dir, "short")}
	if got := paCookie(func(k string) string { return env[k] }); !bytes.Equal(got, good) {
		t.Errorf("%v", got[:10])
	}
	env["HOME"] = "/nonexistent"
	if got := paCookie(func(k string) string { return env[k] }); !bytes.Equal(got, make([]byte, paCookieLen)) {
		t.Errorf("%v", got[:10])
	}
}

func TestPulseChannelMap(t *testing.T) {
	for _, tc := range []struct {
		l     audio.Layout
		chans int
		want  []byte
	}{
		{audio.Mono, 1, []byte{0}},
		{audio.Stereo, 2, []byte{1, 2}},
		{audio.Surround51, 6, []byte{1, 2, 3, 7, 5, 6}},
		{audio.Surround71, 8, []byte{1, 2, 3, 7, 5, 6, 10, 11}},
		{audio.FrontLeft | audio.TopFrontCenter | audio.TopFrontRight, 3, []byte{1, 47, 46}},
		{0, 3, []byte{12, 13, 14}},
		{1 << 30, 1, []byte{12}},
	} {
		if got := paChannelMap(tc.l, tc.chans); !bytes.Equal(got, tc.want) {
			t.Errorf("%#x: %v, want %v", tc.l, got, tc.want)
		}
	}
}

// FuzzPulsePackets gives the client whatever bytes as the server's side.
func FuzzPulsePackets(f *testing.F) {
	var w paWriter
	w.u32(2)
	w.u32(0)
	w.u32(32)
	good := func(b []byte) []byte {
		h := binary.BigEndian.AppendUint32(nil, uint32(len(b)))
		h = append(h, 0xFF, 0xFF, 0xFF, 0xFF)
		return append(append(h, make([]byte, 12)...), b...)
	}
	login := good(w.b)
	w = paWriter{}
	w.u32(2)
	w.u32(1)
	login = append(login, good(w.b)...)
	w = paWriter{}
	w.u32(2)
	w.u32(3)
	fakeSink(&w, "one")
	f.Add(append(slices.Clone(login), good(w.b)...))
	f.Add([]byte("\xff\xff\xff\xff"))
	f.Fuzz(func(t *testing.T, b []byte) {
		client, server := net.Pipe()
		go io.Copy(io.Discard, server)
		go func() { server.Write(b); server.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		p, err := paStart(ctx, client, "x", func(p *paConn) {
			s := &paStream{cfg: config{chans: 2, rate: 48000}, ev: newEvents(), frame: 8, conn: p}
			p.onEvent = s.event
		})
		if err != nil {
			return
		}
		paDevices(ctx, p)
		p.close()
	})
}

// FuzzPulseSink reads a device list entry from whatever bytes.
func FuzzPulseSink(f *testing.F) {
	var w paWriter
	fakeSink(&w, "one")
	f.Add(w.b, uint32(32))
	f.Add(w.b[:40], uint32(21))
	f.Fuzz(func(t *testing.T, b []byte, version uint32) {
		r := &paReader{b: b}
		for len(r.b) > 0 && r.err == nil {
			r.sink(version)
		}
	})
}
