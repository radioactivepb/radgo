package sound

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The other end of PulseAudio's module-tunnel-sink: as much of a sound
// server as that module talks to. It gets the samples of the tunnel's
// sink and asks for them at the rate they play, as a sound card would.

// Commands that only the server's side handles.
const (
	paCmdDeletePlayback     = 4
	paCmdTriggerPlayback    = 43
	paCmdPrebufPlayback     = 60
	paCmdSetStreamName      = 46
	paCmdSetPlaybackAttr    = 72
	paCmdUpdatePlaybackProp = 81
	paCmdUpdateClientProp   = 82
)

// paTunnelModules are the tunnel's names, the one to try first first.
// PulseAudio 16 and 17 have the tunnel this is written for as ...-new and
// an older one beside it, which does not work with this server. The plain
// name is for a release that drops the old one and renames the new one.
var paTunnelModules = []string{"module-tunnel-sink-new", "module-tunnel-sink"}

// paChannelNames are the names of the server's positions, as module
// arguments write them.
var paChannelNames = map[byte]string{
	0: "mono", 1: "front-left", 2: "front-right", 3: "front-center", 4: "rear-center", 5: "rear-left", 6: "rear-right",
	7: "lfe", 8: "front-left-of-center", 9: "front-right-of-center", 10: "side-left", 11: "side-right",
	44: "top-center", 45: "top-front-left", 46: "top-front-right", 47: "top-front-center",
	48: "top-rear-left", 49: "top-rear-right", 50: "top-rear-center",
}

func paChannelList(m []byte) string {
	names := make([]string, len(m))
	for i, p := range m {
		if p >= paChannelAux0 && p < paChannelAux0+32 {
			names[i] = "aux" + strconv.Itoa(int(p-paChannelAux0))
		} else {
			names[i] = paChannelNames[p]
		}
	}
	return strings.Join(names, ",")
}

// tunnelArgs are the arguments of the module.
func tunnelArgs(socket, sink string, c config) string {
	// The description is quoted twice, for the module's arguments and for
	// the property list inside them; leave out what would end a quote.
	desc := strings.Map(func(r rune) rune {
		if r < ' ' || r == '"' || r == '\'' || r == '\\' {
			return -1
		}
		return r
	}, "Captured by "+c.name)
	return fmt.Sprintf("server=unix:%s sink_name=%s format=float32le rate=%d channels=%d channel_map=%s sink_properties='device.description=\"%s\"'",
		socket, sink, c.rate, c.chans, paChannelList(paChannelMap(c.layout, c.chans)), desc)
}

// tunnelDir makes a folder of the program's own for the socket, whose
// path goes into a list of words and must be short.
func tunnelDir() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" || len(base) > 70 || strings.ContainsAny(base, " \t\n'\"\\{}") {
		base = "/tmp"
	}
	return os.MkdirTemp(base, "radgo-capture-")
}

// tunnelSink listens for the tunnel, has the server load it, and serves
// it until release.
func (p *paCapture) tunnelSink(ctx context.Context, c config, out *captureBuffer) error {
	dir, err := tunnelDir()
	if err != nil {
		return err
	}
	// The connection stays when the file is gone, so nothing is left
	// behind however the program ends.
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer l.Close()
	type accepted struct {
		c   net.Conn
		err error
	}
	// One connection: the old module connects while it is loaded, the new
	// one after.
	conns := make(chan accepted, 1)
	go func() {
		conn, err := l.Accept()
		conns <- accepted{conn, err}
	}()
	var module uint32
	for _, name := range paTunnelModules {
		var w paWriter
		w.str(name)
		w.str(tunnelArgs(socket, p.routes.sink, c))
		var r *paReader
		r, err = p.conn.call(ctx, paCmdLoadModule, w.b)
		if err == nil {
			module = r.u32()
			err = r.err
			break
		}
		if !errors.As(err, new(paError)) {
			return err
		}
	}
	if err != nil {
		return fmt.Errorf("the sound server did not load its tunnel module (%w): %w", err, errors.ErrUnsupported)
	}
	unload := func() {
		var w paWriter
		w.u32(module)
		p.ask(paCmdUnloadModule, w.b)
	}
	var conn net.Conn
	select {
	case a := <-conns:
		if a.err != nil {
			unload()
			return a.err
		}
		conn = a.c
	case <-time.After(captureWait):
		unload()
		return fmt.Errorf("the sound server did not connect back; it may run on another computer or in a sandbox: %w", errors.ErrUnsupported)
	case <-ctx.Done():
		unload()
		return ctx.Err()
	}
	t := newPATunnel(conn, c, out)
	go t.serve()
	p.release = func() {
		t.closing()
		unload()
		t.close()
	}
	return nil
}

// paTunnel is the connection of one tunnel.
type paTunnel struct {
	conn  *paConn // for its packet writer only
	out   *captureBuffer
	rate  int
	frame int // bytes

	quit chan struct{}
	once sync.Once

	mu       sync.Mutex
	done     bool // the program is closing
	created  bool
	corked   bool
	base     int64     // bytes "played" at since
	since    time.Time // when it was uncorked
	received int64
	asked    int64
}

// Buffer sizes the tunnel is told, as time.
const (
	tunnelBuffer = 50 * time.Millisecond
	tunnelPiece  = 10 * time.Millisecond
)

func newPATunnel(c net.Conn, cfg config, out *captureBuffer) *paTunnel {
	return &paTunnel{
		conn: &paConn{c: c, version: paVersion, onEnd: func(error) {}},
		out:  out, rate: cfg.rate, frame: 4 * cfg.chans, quit: make(chan struct{}),
	}
}

func (t *paTunnel) bytes(d time.Duration) int64 {
	return int64(d.Seconds()*float64(t.rate)) * int64(t.frame)
}

// closing says that the end of the connection is expected.
func (t *paTunnel) closing() {
	t.mu.Lock()
	t.done = true
	t.mu.Unlock()
}

func (t *paTunnel) close() {
	t.once.Do(func() { close(t.quit) })
	t.conn.close()
}

// serve reads what the tunnel sends until it hangs up.
func (t *paTunnel) serve() {
	go t.pace()
	err := t.read()
	t.mu.Lock()
	expected := t.done
	t.mu.Unlock()
	if !expected {
		t.out.fail(fmt.Errorf("%w: the sound server closed the tunnel: %w", ErrDeviceLost, err))
	}
	t.close()
}

func (t *paTunnel) read() error {
	br := bufio.NewReader(t.conn.c)
	var d [paDescriptorSize]byte
	var body []byte
	for {
		if _, err := io.ReadFull(br, d[:]); err != nil {
			return err
		}
		n := binary.BigEndian.Uint32(d[:])
		channel := binary.BigEndian.Uint32(d[4:])
		if n > paMaxPacket {
			return fmt.Errorf("%w: %d bytes", errPacket, n)
		}
		if int(n) > cap(body) {
			body = make([]byte, n)
		}
		if _, err := io.ReadFull(br, body[:n]); err != nil {
			return err
		}
		if channel != paInvalid {
			t.out.write(body[:n])
			t.mu.Lock()
			t.received += int64(n)
			t.mu.Unlock()
			continue
		}
		r := &paReader{b: body[:n]}
		cmd, tag := r.u32(), r.u32()
		if r.err != nil {
			return r.err
		}
		if err := t.command(cmd, tag, r); err != nil {
			return err
		}
	}
}

// command answers one command.
func (t *paTunnel) command(cmd, tag uint32, r *paReader) error {
	var w paWriter
	w.u32(paCmdReply)
	w.u32(tag)
	attr := func() { // maxlength, tlength, prebuf, minreq
		w.u32(uint32(4 * t.bytes(tunnelBuffer)))
		w.u32(uint32(t.bytes(tunnelBuffer)))
		w.u32(uint32(t.frame))
		w.u32(uint32(t.bytes(tunnelPiece)))
	}
	latency := func() {
		w.b = append(w.b, 'U')
		w.b = binary.BigEndian.AppendUint64(w.b, uint64(tunnelBuffer.Microseconds()))
	}
	tagged64 := func(tag byte, v int64) {
		w.b = append(w.b, tag)
		w.b = binary.BigEndian.AppendUint64(w.b, uint64(v))
	}
	switch cmd {
	case paCmdAuth:
		w.u32(paVersion) // without the flags for shared memory
	case paCmdSetClientName:
		w.u32(0) // the client's index
	case paCmdCreatePlayback:
		format, chans, rate := r.sampleSpec()
		// The module wants its own channel map back.
		r.tag('m')
		positions := r.take(int(r.raw8()))
		r.u32() // sink index and name
		r.str()
		r.u32() // maxlength
		corked := r.boolean()
		if r.err != nil {
			return r.err
		}
		if format != paSampleFloat32 || int(chans)*4 != t.frame || int(rate) != t.rate {
			return fmt.Errorf("the tunnel sends format %d, %d channels at %d Hz", format, chans, rate)
		}
		missing := t.bytes(tunnelBuffer)
		t.mu.Lock()
		t.created, t.corked, t.since, t.asked = true, corked, time.Now(), missing
		t.mu.Unlock()
		w.u32(0) // channel
		w.u32(0) // stream index
		w.u32(uint32(missing))
		attr()
		w.sampleSpec(format, chans, rate)
		w.channelMap(positions)
		w.u32(0) // sink index and name
		w.str("capture")
		w.bools(false) // not suspended
		latency()
		w.b = append(w.b, 'f') // format: PCM and no properties
		w.u8(1)
		w.proplist()
	case paCmdCorkPlayback:
		r.u32()
		corked := r.boolean()
		if r.err != nil {
			return r.err
		}
		t.mu.Lock()
		now := time.Now()
		t.base, t.since, t.corked = t.played(now), now, corked
		t.mu.Unlock()
	case paCmdGetLatency:
		r.u32()
		r.tag('T')
		sent := r.take(8)
		if r.err != nil {
			return r.err
		}
		t.mu.Lock()
		now := time.Now()
		written, read, playing := t.received, min(t.played(now), t.received), !t.corked
		t.mu.Unlock()
		tagged64('U', tunnelBuffer.Microseconds()) // sink
		tagged64('U', 0)                           // source
		w.bools(playing)
		w.b = append(append(w.b, 'T'), sent...)
		w.timeval(uint32(now.Unix()), uint32(now.Nanosecond()/1000))
		tagged64('r', written)
		tagged64('r', read)
		tagged64('R', 0)    // not played for want of data
		tagged64('R', read) // played
	case paCmdSetPlaybackAttr:
		attr()
		latency()
	case paCmdSubscribe, paCmdDrainPlayback, paCmdFlushPlayback, paCmdTriggerPlayback, paCmdPrebufPlayback,
		paCmdDeletePlayback, paCmdSetStreamName, paCmdUpdatePlaybackProp, paCmdUpdateClientProp:
		// Nothing to do but to say yes.
	default:
		w = paWriter{}
		w.u32(paCmdError)
		w.u32(tag)
		w.u32(paErrNotSupport)
	}
	return t.conn.packet(paInvalid, w.b)
}

// played returns how many bytes a card would have played by now. t.mu is
// held.
func (t *paTunnel) played(now time.Time) int64 {
	if t.corked || t.since.IsZero() {
		return t.base
	}
	return t.base + t.bytes(now.Sub(t.since))
}

// pace asks for samples as the time passes.
func (t *paTunnel) pace() {
	tick := time.NewTicker(tunnelPiece)
	defer tick.Stop()
	for {
		select {
		case <-t.quit:
			return
		case now := <-tick.C:
			t.mu.Lock()
			var n int64
			if t.created && !t.corked {
				n = t.played(now) + t.bytes(tunnelBuffer) - t.asked
				// After a long stall, go on from now instead of asking
				// for all that was missed at once.
				if most := 4 * t.bytes(tunnelBuffer); n > most {
					t.base -= n - most
					n = most
				}
				n = max(n, 0) / int64(t.frame) * int64(t.frame)
				t.asked += n
			}
			t.mu.Unlock()
			if n == 0 {
				continue
			}
			var w paWriter
			w.u32(paCmdRequest)
			w.u32(paInvalid)
			w.u32(0) // channel
			w.u32(uint32(n))
			if t.conn.packet(paInvalid, w.b) != nil {
				return
			}
		}
	}
}
