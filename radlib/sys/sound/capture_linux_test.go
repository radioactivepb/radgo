package sound

// These tests take sound from a fake server, which plays both the server
// that the Capture talks to and the module that connects to the Capture.
// capture_server_linux_test.go does the same with real ones.

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeInput struct {
	index, sink uint32
	pid         int
}

type fakeMixer struct {
	t      *testing.T
	server string // the name it gives
	refuse bool   // to load modules
	lose   int    // so many moves get a yes and are not made

	mu     sync.Mutex
	sinks  map[uint32]string
	def    string
	inputs []fakeInput
	client net.Conn // the Capture's connection
	wmu    sync.Mutex
	tunnel net.Conn // the module's
	asked  int      // bytes the Capture asked of the tunnel
	args   string
	own    uint32 // index of the Capture's sink
	gone   bool   // it was unloaded
}

const speakers, headphones, captured = 1, 2, 9

func startFakeMixer(t *testing.T, server string) *fakeMixer {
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
	t.Setenv("XDG_RUNTIME_DIR", dir)
	m := &fakeMixer{t: t, server: server, sinks: map[uint32]string{speakers: "speakers", headphones: "headphones"}, def: "speakers"}
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		m.mu.Lock()
		m.client = c
		m.mu.Unlock()
		m.serve(c)
	}()
	t.Cleanup(m.hangUp)
	return m
}

func (m *fakeMixer) hangUp() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range []net.Conn{m.client, m.tunnel} {
		if c != nil {
			c.Close()
		}
	}
}

// send writes one packet: a command, or samples on channel 0.
func (m *fakeMixer) send(c net.Conn, channel uint32, body []byte) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	(&paConn{c: c, version: paVersion, onEnd: func(error) {}}).packet(channel, body)
}

func (m *fakeMixer) sinkIndex(name string) uint32 {
	for i, n := range m.sinks {
		if n == name {
			return i
		}
	}
	return paInvalid
}

// add starts a stream and says so.
func (m *fakeMixer) add(in fakeInput) {
	m.mu.Lock()
	m.inputs = append(m.inputs, in)
	c := m.client
	m.mu.Unlock()
	var w paWriter
	w.u32(paCmdSubscribeEvent)
	w.u32(paInvalid)
	w.u32(2)
	w.u32(in.index)
	m.send(c, paInvalid, w.b)
}

// on returns the sink that a stream plays on.
func (m *fakeMixer) on(index uint32) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, in := range m.inputs {
		if in.index == index {
			if in.sink == captured {
				return "captured"
			}
			return m.sinks[in.sink]
		}
	}
	return ""
}

func (m *fakeMixer) serve(c net.Conn) {
	br := bufio.NewReader(c)
	for {
		var h [20]byte
		if _, err := io.ReadFull(br, h[:]); err != nil {
			return
		}
		body := make([]byte, int(h[2])<<8|int(h[3]))
		if _, err := io.ReadFull(br, body); err != nil {
			return
		}
		r := &paReader{b: body}
		cmd, tag := r.u32(), r.u32()
		var w paWriter
		w.u32(paCmdReply)
		w.u32(tag)
		answer := true
		m.mu.Lock()
		switch cmd {
		case paCmdAuth:
			w.u32(35)
		case paCmdSetClientName:
			w.u32(5)
		case paCmdGetServerInfo:
			for _, s := range []string{m.server, "1", "user", "host"} {
				w.str(s)
			}
			w.sampleSpec(5, 2, 48000)
			w.str(m.def)
		case paCmdGetSinkInfoList:
			for i, n := range m.sinks {
				fakeSinkAt(&w, i, n)
			}
		case paCmdSubscribe:
		case paCmdGetSinkInputInfoList:
			for _, in := range m.inputs {
				w.u32(in.index)
				w.str("Playback")
				w.u32(paInvalid)
				w.u32(1)
				w.u32(in.sink)
				w.sampleSpec(5, 2, 48000)
				w.channelMap([]byte{1, 2})
				w.volume(2)
				w.raw64('U', 0)
				w.raw64('U', 0)
				w.str("resampler")
				w.str("driver")
				w.bools(false)
				w.proplist("application.process.id", strconv.Itoa(in.pid))
				w.bools(false, true, true)
				w.b = append(w.b, 'f')
				w.u8(1)
				w.proplist()
			}
		case paCmdMoveSinkInput:
			index := r.u32()
			r.u32()
			to := m.sinkIndex(r.str())
			if m.lose > 0 {
				m.lose--
				break
			}
			if to == paInvalid {
				w = paWriter{}
				w.u32(paCmdError)
				w.u32(tag)
				w.u32(paErrNoEntity)
				break
			}
			for i := range m.inputs {
				if m.inputs[i].index == index {
					m.inputs[i].sink = to
				}
			}
		case paCmdLoadModule:
			name := r.str()
			m.args = r.str()
			if m.refuse {
				w = paWriter{}
				w.u32(paCmdError)
				w.u32(tag)
				w.u32(paErrAccess)
				break
			}
			if name != "module-tunnel-sink-new" {
				m.t.Errorf("module %q", name)
			}
			socket, rest, _ := strings.Cut(strings.TrimPrefix(m.args, "server=unix:"), " ")
			sink, _, _ := strings.Cut(strings.TrimPrefix(rest, "sink_name="), " ")
			m.sinks[captured] = sink
			go m.playTunnel(socket)
			w.u32(77)
		case paCmdUnloadModule:
			if r.u32() != 77 {
				m.t.Error("another module unloaded")
			}
			delete(m.sinks, captured)
			m.gone = true
		case paCmdCreateRecord:
			_, chans, rate := r.sampleSpec()
			r.channelMap()
			r.u32()
			r.str()
			r.u32()
			r.boolean()
			r.u32()
			for range 9 {
				r.boolean()
			}
			props := map[string]string{}
			r.props(func(k, v string) { props[k] = v })
			if props["media.class"] != "Audio/Sink" || chans != 2 || rate != 48000 {
				m.t.Errorf("record stream %d %d %v", chans, rate, props)
			}
			m.sinks[captured] = props["node.name"]
			answer = false // the answer comes when something plays
		default:
			m.t.Errorf("command %d", cmd)
		}
		m.mu.Unlock()
		if r.err != nil {
			m.t.Errorf("command %d: %v", cmd, r.err)
		}
		if answer {
			m.send(c, paInvalid, w.b)
		}
	}
}

// playTunnel does what module-tunnel-sink does: it logs in, makes a
// stream and sends what is asked for.
func (m *fakeMixer) playTunnel(socket string) {
	c, err := net.Dial("unix", socket)
	if err != nil {
		m.t.Error(err)
		return
	}
	m.mu.Lock()
	m.tunnel = c
	m.mu.Unlock()
	br := bufio.NewReader(c)
	read := func() (*paReader, uint32) {
		var h [20]byte
		if _, err := io.ReadFull(br, h[:]); err != nil {
			return nil, 0
		}
		body := make([]byte, int(h[2])<<8|int(h[3]))
		if _, err := io.ReadFull(br, body); err != nil {
			return nil, 0
		}
		r := &paReader{b: body}
		cmd := r.u32()
		r.u32()
		return r, cmd
	}
	call := func(cmd uint32, f func(w *paWriter)) *paReader {
		var w paWriter
		w.u32(cmd)
		w.u32(1)
		f(&w)
		m.send(c, paInvalid, w.b)
		for {
			r, got := read()
			if r == nil || got != paCmdRequest {
				if got != paCmdReply && r != nil {
					m.t.Errorf("command %d answered with %d", cmd, got)
				}
				return r
			}
		}
	}
	call(paCmdAuth, func(w *paWriter) { w.u32(35); w.arbitrary(make([]byte, 256)) })
	call(paCmdSetClientName, func(w *paWriter) { w.proplist("application.name", "PulseAudio") })
	r := call(paCmdCreatePlayback, func(w *paWriter) {
		w.sampleSpec(paSampleFloat32, 2, 48000)
		w.channelMap([]byte{1, 2})
		w.u32(paInvalid)
		w.null()
		w.u32(paInvalid)
		w.bools(true) // corked
	})
	if r == nil {
		return
	}
	r.u32() // channel
	r.u32()
	asked := int(r.u32())
	call(paCmdSetPlaybackAttr, func(w *paWriter) { w.u32(0) })
	call(paCmdCorkPlayback, func(w *paWriter) { w.u32(0); w.bools(false) })
	l := call(paCmdGetLatency, func(w *paWriter) { w.u32(0); w.timeval(0, 0) })
	if l != nil && l.usec() != uint64(tunnelBuffer.Microseconds()) {
		m.t.Error("latency")
	}
	// Send what was asked for at the start, then what is asked for later.
	var sent float32
	for {
		data := make([]float32, asked/4)
		for i := range data {
			sent++
			data[i] = sent
		}
		m.send(c, 0, floats(data...))
		r, cmd := read()
		if r == nil {
			return
		}
		asked = 0
		if cmd == paCmdRequest {
			r.u32()
			asked = int(r.u32())
			m.mu.Lock()
			m.asked += asked
			m.mu.Unlock()
		}
	}
}

// inOrder reads n samples and checks that they count up from 1.
func inOrder(t *testing.T, c *Capture, n int) {
	t.Helper()
	timer := time.AfterFunc(5*time.Second, func() { c.Close() })
	defer timer.Stop()
	buf := make([]float32, 960)
	next := float32(1)
	for int(next) <= n {
		k, err := c.ReadFloat32(buf)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range buf[:k] {
			if v != next {
				t.Fatalf("sample %v, want %v", v, next)
			}
			next++
		}
	}
}

func testRouting(t *testing.T, m *fakeMixer, c *Capture) {
	t.Helper()
	// A stream of a process that this one started is taken, one of another
	// is not, and one that the server put on the silent sink goes away.
	child := exec.Command("sleep", "60")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { child.Process.Kill(); child.Wait() })
	m.add(fakeInput{index: 20, sink: speakers, pid: child.Process.Pid})
	eventually(t, "the child's stream is taken", func() bool { return m.on(20) == "captured" })
	m.add(fakeInput{index: 21, sink: captured, pid: 1})
	eventually(t, "another stream is sent away", func() bool { return m.on(21) == "speakers" })
	if got := m.on(11); got != "speakers" {
		t.Errorf("the other program plays on %q", got)
	}
}

func TestCaptureFakePulse(t *testing.T) {
	m := startFakeMixer(t, "pulseaudio")
	m.inputs = []fakeInput{{10, headphones, os.Getpid()}, {11, speakers, 1}}
	c, err := CaptureProgram(context.Background(), os.Getpid(), &CaptureOptions{Name: `My "Radio" 'App'`})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got := m.on(10); got != "captured" {
		t.Errorf("the stream plays on %q", got)
	}
	m.mu.Lock()
	args := m.args
	m.mu.Unlock()
	if !strings.Contains(args, ` format=float32le rate=48000 channels=2 channel_map=front-left,front-right sink_properties='device.description="Captured by My Radio App"'`) {
		t.Errorf("arguments: %s", args)
	}
	if c.Heard() {
		t.Error("Heard")
	}
	inOrder(t, c, 48000/4) // more than the first request holds
	if left, _ := filepath.Glob(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "radgo-capture-*")); len(left) > 0 {
		t.Errorf("the socket is still there: %v", left)
	}
	testRouting(t, m, c)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if got := []string{m.on(10), m.on(20), m.on(21)}; !slices.Equal(got, []string{"headphones", "speakers", "speakers"}) {
		t.Errorf("after Close the streams play on %q", got)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.gone {
		t.Error("the module is still loaded")
	}
}

func TestCaptureFakePipeWire(t *testing.T) {
	m := startFakeMixer(t, "PulseAudio (on PipeWire 1.0.5)")
	m.inputs = []fakeInput{{10, headphones, os.Getpid()}, {11, speakers, 1}}
	c, err := CaptureProgram(context.Background(), os.Getpid(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got := m.on(10); got != "captured" {
		t.Errorf("the stream plays on %q", got)
	}
	m.mu.Lock()
	client := m.client
	m.mu.Unlock()
	m.send(client, 0, floats(1, 2, 3))
	m.send(client, 0, floats(4, 5, 6))
	inOrder(t, c, 6)
	testRouting(t, m, c)
	// The server goes away: what arrived is read, then the loss is told.
	m.send(client, 0, floats(1, 1))
	time.Sleep(50 * time.Millisecond)
	m.hangUp()
	buf := make([]float32, 8)
	n, err := c.ReadFloat32(buf)
	if n != 2 || err != nil {
		t.Errorf("read %d, %v", n, err)
	}
	if _, err := c.ReadFloat32(buf); !errors.Is(err, ErrDeviceLost) {
		t.Errorf("the error is %v", err)
	}
	if err := c.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// TestCaptureMoveLost: PipeWire says yes to a move and now and then does not
// make it, which no event tells.
func TestCaptureMoveLost(t *testing.T) {
	m := startFakeMixer(t, "PulseAudio (on PipeWire 1.0.5)")
	m.inputs = []fakeInput{{10, headphones, os.Getpid()}}
	m.lose = 1
	c, err := CaptureProgram(context.Background(), os.Getpid(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for end := time.Now().Add(5 * time.Second); m.on(10) != "captured"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the stream stays on %q", m.on(10))
		}
	}
}

func TestCaptureTunnelLost(t *testing.T) {
	m := startFakeMixer(t, "pulseaudio")
	c, err := CaptureProgram(context.Background(), os.Getpid(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	inOrder(t, c, 100)
	// The module is unloaded by someone else.
	m.mu.Lock()
	m.tunnel.Close()
	m.mu.Unlock()
	timer := time.AfterFunc(5*time.Second, func() { c.Close() })
	defer timer.Stop()
	buf := make([]float32, 4800)
	for {
		if _, err := c.ReadFloat32(buf); err != nil {
			if !errors.Is(err, ErrDeviceLost) {
				t.Errorf("the error is %v", err)
			}
			return
		}
	}
}

func TestCaptureRefused(t *testing.T) {
	m := startFakeMixer(t, "pulseaudio")
	m.refuse = true
	if _, err := CaptureProgram(context.Background(), os.Getpid(), nil); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("the error is %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "radgo-capture-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestCaptureNoServer(t *testing.T) {
	t.Setenv("PULSE_SERVER", "unix:"+filepath.Join(t.TempDir(), "none"))
	if _, err := CaptureProgram(context.Background(), os.Getpid(), nil); !errors.Is(err, ErrNoDevice) {
		t.Errorf("the error is %v", err)
	}
}

func TestCaptureDescends(t *testing.T) {
	parents := map[int]int{40: 30, 30: 20, 20: 1, 50: 1, 60: 70, 70: 60}
	parent := func(pid int) int { return parents[pid] }
	for _, c := range []struct {
		pid, root int
		want      bool
	}{{20, 20, true}, {40, 20, true}, {20, 40, false}, {50, 20, false}, {60, 20, false}, {40, 1, true}} {
		if got := descends(c.pid, c.root, parent); got != c.want {
			t.Errorf("descends(%d, %d) = %v", c.pid, c.root, got)
		}
	}
	if got := procParent(os.Getpid()); got != os.Getppid() {
		t.Errorf("parent %d, want %d", got, os.Getppid())
	}
	belongs := belongsTo(os.Getpid(), procStart(os.Getpid()), "here")
	me := strconv.Itoa(os.Getpid())
	for _, c := range []struct {
		pid, host string
		want      bool
	}{{me, "here", true}, {me, "", true}, {me, "elsewhere", false}, {"", "here", false}, {"x", "here", false}} {
		props := map[string]string{"application.process.id": c.pid, "application.process.host": c.host}
		if got := belongs(props); got != c.want {
			t.Errorf("belongs(%q, %q) = %v", c.pid, c.host, got)
		}
	}
	// The captured program ended, and another one got its ID.
	if belongsTo(os.Getpid(), "1", "here")(map[string]string{"application.process.id": me}) {
		t.Error("another program with the same ID belongs")
	}
}

// TestCaptureUnplugged: with the last output unplugged, the server puts
// every program on the Capture's sink. They were all heard in it, and stayed
// there when there was an output again.
func TestCaptureUnplugged(t *testing.T) {
	yes := map[string]string{"mine": "yes"}
	r := newCaptureRoutes("cap", func(p map[string]string) bool { return p["mine"] == "yes" })
	sinks := map[uint32]string{1: "speakers", 8: captureSinkPrefix + "other", 9: "cap"}
	inputs := []paInput{{10, 9, yes}, {11, 1, nil}}
	if got := r.plan(inputs, sinks, "speakers"); len(got) != 0 || r.mixed {
		t.Fatalf("at first %v, %v", got, r.mixed)
	}
	inputs[1].sink = 9
	delete(sinks, 1)
	if got := r.plan(inputs, sinks, "cap"); !slices.Equal(got, []paMove{{11, captureSinkPrefix + "other"}}) {
		t.Errorf("with another Capture's sink %v", got)
	}
	delete(sinks, 8)
	for range 2 * captureTries {
		if got := r.plan(inputs, sinks, "cap"); len(got) != 0 || !r.mixed {
			t.Fatalf("with no other sink %v, %v", got, r.mixed)
		}
	}
	sinks[2], sinks[3] = "usb", captureSinkPrefix+"third"
	if got := r.plan(inputs, sinks, "cap"); !slices.Equal(got, []paMove{{11, "usb"}}) {
		t.Errorf("plugged in again %v", got)
	}
	if got := r.restore(inputs, sinks, "cap"); !slices.Equal(got, []paMove{{10, "usb"}, {11, "usb"}}) {
		t.Errorf("restore %v", got)
	}
	inputs[1].sink = 2
	if got := r.plan(inputs, sinks, "cap"); len(got) != 0 || r.mixed {
		t.Errorf("at last %v, %v", got, r.mixed)
	}
}

func TestCaptureRoutes(t *testing.T) {
	mine := func(p map[string]string) bool { return p["mine"] == "yes" }
	yes := map[string]string{"mine": "yes"}
	sinks := map[uint32]string{1: "speakers", 2: "usb", 9: "cap"}
	r := newCaptureRoutes("cap", mine)
	got := r.plan([]paInput{{10, 2, yes}, {11, 1, nil}}, sinks, "speakers")
	if !slices.Equal(got, []paMove{{10, "cap"}}) {
		t.Fatalf("first %v", got)
	}
	// A move that does not arrive is not made for ever.
	n := 0
	for range 10 {
		n += len(r.plan([]paInput{{10, 2, yes}}, sinks, "speakers"))
	}
	if n != captureTries-1 {
		t.Errorf("tried %d more times", n)
	}
	// It stays the program's when its process can no longer be told.
	if got = r.plan([]paInput{{10, 9, nil}}, sinks, "speakers"); len(got) != 0 {
		t.Errorf("moved away: %v", got)
	}
	// The user makes the silent sink the default: others still go to what
	// was the default.
	if got = r.plan([]paInput{{10, 9, nil}, {12, 9, nil}}, sinks, "cap"); !slices.Equal(got, []paMove{{12, "speakers"}}) {
		t.Errorf("with the silent sink as default: %v", got)
	}
	// Back to where it was, or to the default when that is gone.
	if got = r.restore([]paInput{{10, 9, nil}, {11, 1, nil}}, sinks, "speakers"); !slices.Equal(got, []paMove{{10, "usb"}}) {
		t.Errorf("restore %v", got)
	}
	delete(sinks, 2)
	if got = r.restore([]paInput{{10, 9, nil}}, sinks, "speakers"); !slices.Equal(got, []paMove{{10, "speakers"}}) {
		t.Errorf("restore without the old sink %v", got)
	}
}
