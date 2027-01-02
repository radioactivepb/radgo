package sound

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// How one program's sound is taken, on both sound servers: a silent
// output of the Capture's own is made, the program's streams are moved to
// it, and what arrives there is what the program plays. The output must
// go away with the capturing program, however that ends, or the captured
// program would stay silent:
//
//   - PipeWire lets a recording stream say that it is an output
//     (media.class Audio/Sink). It is one, and it is gone with its
//     connection.
//   - PulseAudio has no such thing. There the output is a tunnel
//     (module-tunnel-sink-new) to a server that this package plays, and
//     PulseAudio removes it when that server hangs up.
//
// Either way the server then moves the streams back by itself.

const (
	paCmdCreateRecord         = 5
	paCmdRecordStreamKilled   = 65
	paCmdGetSinkInputInfoList = 30
	paCmdLoadModule           = 51
	paCmdUnloadModule         = 52
	paCmdMoveSinkInput        = 67
	paSubscribeSinkInput      = 0x0004
)

// The program's streams are moved, so it is not heard.
const captureHeard = false

// captureWait bounds each question to the server after the setup, and the
// wait for the new output to appear.
const captureWait = 5 * time.Second

// captureSinkPrefix begins the names of the Captures' sinks.
const captureSinkPrefix = "radgo-capture-"

// captureAgain is when to look whether the moved streams arrived.
const captureAgain = 500 * time.Millisecond

// captureTries is how often a stream is moved that does not arrive.
const captureTries = 3

// paInput is a stream that plays: a "sink input".
type paInput struct {
	index, sink uint32
	props       map[string]string
}

// input reads one entry of a GET_SINK_INPUT_INFO_LIST reply, of protocol
// version 21 or later.
func (r *paReader) input() (in paInput) {
	in.index = r.u32()
	r.str() // name
	r.u32() // module
	r.u32() // client
	in.sink = r.u32()
	r.sampleSpec()
	r.channelMap()
	r.cvolume()
	r.usec()    // buffer
	r.usec()    // sink
	r.str()     // resampler
	r.str()     // driver
	r.boolean() // muted
	in.props = map[string]string{}
	r.props(func(k, v string) { in.props[k] = v })
	r.boolean() // corked
	r.boolean() // has a volume
	r.boolean() // volume can be set
	r.formatInfo()
	return in
}

// paMove takes a stream to the sink with that name.
type paMove struct {
	input uint32
	sink  string
}

// captureRoutes decides which streams go where.
type captureRoutes struct {
	sink   string // the Capture's own
	home   string // the system's default, as last seen not being sink
	belong func(props map[string]string) bool

	mine  map[uint32]bool   // streams that are the program's
	from  map[uint32]string // where they were
	tries map[uint32]int    // moves that have not arrived
	mixed bool              // streams of other programs are on sink
}

func newCaptureRoutes(sink string, belong func(map[string]string) bool) *captureRoutes {
	return &captureRoutes{sink: sink, belong: belong,
		mine: map[uint32]bool{}, from: map[uint32]string{}, tries: map[uint32]int{}}
}

// plan returns the moves to make: the program's streams to the Capture's
// sink, and other streams away from it. A server can put a new stream
// there, because it remembers where a program of that name played last,
// or because the user picked it as the default.
func (c *captureRoutes) plan(inputs []paInput, sinks map[uint32]string, def string) []paMove {
	c.findHome(sinks, def)
	c.mixed = false
	var out []paMove
	there := map[uint32]bool{}
	for _, in := range inputs {
		there[in.index] = true
		at := sinks[in.sink]
		if !c.mine[in.index] && c.belong(in.props) {
			c.mine[in.index] = true
		}
		var to string
		switch {
		case c.mine[in.index] && at != c.sink:
			if _, ok := c.from[in.index]; !ok && at != "" {
				c.from[in.index] = at
			}
			to = c.sink
		case !c.mine[in.index] && at == c.sink:
			c.mixed = true
			to = c.home
		}
		if to == "" {
			delete(c.tries, in.index)
			continue
		}
		if c.tries[in.index] < captureTries {
			c.tries[in.index]++
			out = append(out, paMove{in.index, to})
		}
	}
	// Server indexes are not used again; forget the streams that ended.
	for i := range c.mine {
		if !there[i] {
			delete(c.mine, i)
			delete(c.from, i)
		}
	}
	for i := range c.tries {
		if !there[i] {
			delete(c.tries, i)
		}
	}
	return out
}

// findHome says where streams go that should not be on the Capture's sink.
// That is the default, unless the server made the Capture's the default.
func (c *captureRoutes) findHome(sinks map[uint32]string, def string) {
	if def != c.sink && def != "" {
		c.home = def
		return
	}
	// The last default may have been unplugged. Then any other sink does,
	// but one of another Capture only if there is nothing else.
	var best string
	for _, name := range sinks {
		if name == c.home {
			return
		}
		if name == c.sink || name == "" {
			continue
		}
		other, than := strings.HasPrefix(name, captureSinkPrefix), strings.HasPrefix(best, captureSinkPrefix)
		if best == "" || than && !other || than == other && name < best {
			best = name
		}
	}
	c.home = best
}

// restore returns the moves that take every stream off the Capture's
// sink: back to where it was, or to the default.
func (c *captureRoutes) restore(inputs []paInput, sinks map[uint32]string, def string) []paMove {
	c.findHome(sinks, def)
	have := map[string]bool{}
	for _, name := range sinks {
		have[name] = true
	}
	var out []paMove
	for _, in := range inputs {
		if sinks[in.sink] != c.sink && !c.mine[in.index] {
			continue
		}
		to := c.from[in.index]
		if to == c.sink || !have[to] {
			to = c.home
		}
		if to != "" {
			out = append(out, paMove{in.index, to})
		}
	}
	return out
}

// descends reports whether the process pid is root or was started by it,
// directly or through others.
func descends(pid, root int, parent func(int) int) bool {
	for range 1000 {
		if pid == root {
			return true
		}
		if pid <= 1 {
			break
		}
		pid = parent(pid)
	}
	return false
}

// procStat returns the fields of /proc/pid/stat from the state on, or nil.
func procStat(pid int) []string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil
	}
	// "pid (name) state ppid ...", where the name can hold anything.
	s := string(b)
	return strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
}

// procParent returns the parent of a process, or 0.
func procParent(pid int) int {
	f := procStat(pid)
	if len(f) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(f[1])
	return n
}

// procStart returns when a process started, in the system's own unit. With
// the ID it names a process for good: the ID alone is given to another one
// some time after the process ended.
func procStart(pid int) string {
	if f := procStat(pid); len(f) > 19 {
		return f[19]
	}
	return ""
}

// belongsTo reports whether a stream is of the process root or of one it
// started. The start is procStart of root.
func belongsTo(root int, start, host string) func(map[string]string) bool {
	return func(props map[string]string) bool {
		// Streams from another computer have IDs of their own.
		if h := props["application.process.host"]; h != "" && host != "" && h != host {
			return false
		}
		pid, err := strconv.Atoi(props["application.process.id"])
		return err == nil && pid > 0 && descends(pid, root, procParent) && procStart(root) == start
	}
}

// paCapture is the capture of one program.
type paCapture struct {
	conn    *paConn
	out     *captureBuffer
	routes  *captureRoutes
	changed chan struct{}
	quit    chan struct{}
	done    chan struct{}
	release func() // removes the sink, as far as the connection does not
}

// openCapture starts taking the sound of the process pid.
func openCapture(ctx context.Context, pid int, c config, out *captureBuffer) (func() error, error) {
	if _, err := os.Stat("/proc/" + strconv.Itoa(pid)); err != nil {
		return nil, fmt.Errorf("sound: capturing process %d: %w", pid, err)
	}
	var random [4]byte
	rand.Read(random[:])
	sink := fmt.Sprintf(captureSinkPrefix+"%d-%x", os.Getpid(), random)
	host, _ := os.Hostname()
	p := &paCapture{
		out:     out,
		routes:  newCaptureRoutes(sink, belongsTo(pid, procStart(pid), host)),
		changed: make(chan struct{}, 1),
		quit:    make(chan struct{}),
		done:    make(chan struct{}),
		release: func() {},
	}
	conn, err := paDial(ctx, c.name, func(pc *paConn) {
		pc.onEvent = func(cmd uint32, _ *paReader) {
			switch cmd {
			case paCmdSubscribeEvent:
				select {
				case p.changed <- struct{}{}:
				default:
				}
			case paCmdRecordStreamKilled:
				out.fail(fmt.Errorf("%w: the sound server ended the stream", ErrDeviceLost))
			}
		}
		pc.onData = out.write
		pc.onEnd = func(err error) { out.fail(fmt.Errorf("%w: %w", ErrDeviceLost, err)) }
	})
	if err != nil {
		return nil, err
	}
	p.conn = conn
	if err := p.start(ctx, c, out); err != nil {
		p.release()
		conn.close()
		return nil, fmt.Errorf("sound: capturing process %d: %w", pid, err)
	}
	go p.watch()
	return p.close, nil
}

// start makes the sink and moves what plays to it.
func (p *paCapture) start(ctx context.Context, c config, out *captureBuffer) error {
	server, _, err := p.serverInfo(ctx)
	if err != nil {
		return err
	}
	var failed <-chan error
	if strings.Contains(server, "PipeWire") {
		failed, err = p.pipewireSink(c)
	} else {
		err = p.tunnelSink(ctx, c, out)
	}
	if err != nil {
		return err
	}
	var w paWriter
	w.u32(paSubscribeSink | paSubscribeSinkInput | paSubscribeSrv)
	if _, err := p.conn.call(ctx, paCmdSubscribe, w.b); err != nil {
		return err
	}
	// PipeWire takes a moment to show a new sink.
	timeout := time.After(captureWait)
	for {
		sinks, err := p.sinks(ctx)
		if err != nil {
			return err
		}
		if hasSink(sinks, p.routes.sink) {
			break
		}
		select {
		case err := <-failed:
			return err
		case <-timeout:
			return fmt.Errorf("the sound server did not make the silent output: %w", errors.ErrUnsupported)
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	return p.route(ctx)
}

// pipewireSink makes a recording stream that is an output. The returned
// channel gets the error if the server refuses it; the answer to a stream
// it accepts comes only when something plays.
func (p *paCapture) pipewireSink(c config) (<-chan error, error) {
	var w paWriter
	w.sampleSpec(paSampleFloat32, byte(c.chans), uint32(c.rate))
	w.channelMap(paChannelMap(c.layout, c.chans))
	w.u32(paInvalid)                          // source index
	w.null()                                  // source name
	w.u32(paInvalid)                          // most bytes queued
	w.bools(false)                            // not corked
	w.u32(uint32(c.rate / 100 * c.chans * 4)) // bytes per piece: 10 ms
	w.bools(false, false, false, false, false, false, false)
	w.bools(false, true) // no peaks; the latency is to include the device's
	w.proplist("media.name", "Captured sound",
		"media.class", "Audio/Sink",
		"node.name", p.routes.sink,
		"node.description", "Captured by "+c.name,
		"node.virtual", "true",
		"node.autoconnect", "false")
	w.u32(paInvalid)      // no single stream to record
	w.bools(false)        // no early requests
	w.bools(false, false) // suspending as usual
	w.u8(0)               // no other formats
	w.volume(c.chans)
	w.bools(false, false, false, false, false) // volume and mute not set, volume absolute, no passthrough
	failed := make(chan error, 1)
	_, err := p.conn.send(paCmdCreateRecord, w.b, func(_ *paReader, err error) {
		if err != nil {
			failed <- fmt.Errorf("opening the stream: %w", err)
		}
	})
	return failed, err
}

// ask calls a command after the setup.
func (p *paCapture) ask(cmd uint32, body []byte) (*paReader, error) {
	ctx, cancel := context.WithTimeout(context.Background(), captureWait)
	defer cancel()
	return p.conn.call(ctx, cmd, body)
}

// serverInfo returns the server's name and the default sink.
func (p *paCapture) serverInfo(ctx context.Context) (name, def string, err error) {
	r, err := p.conn.call(ctx, paCmdGetServerInfo, nil)
	if err != nil {
		return "", "", err
	}
	name = r.str()
	r.str() // version, user and host
	r.str()
	r.str()
	r.sampleSpec()
	def = r.str()
	return name, def, r.err
}

// sinks returns the names of the sinks by their index.
func (p *paCapture) sinks(ctx context.Context) (map[uint32]string, error) {
	r, err := p.conn.call(ctx, paCmdGetSinkInfoList, nil)
	if err != nil {
		return nil, err
	}
	out := map[uint32]string{}
	for len(r.b) > 0 && r.err == nil {
		s := r.sink(p.conn.version)
		out[s.index] = s.name
	}
	return out, r.err
}

func hasSink(sinks map[uint32]string, name string) bool {
	for _, n := range sinks {
		if n == name {
			return true
		}
	}
	return false
}

// state asks for what captureRoutes decides with.
func (p *paCapture) state(ctx context.Context) (inputs []paInput, sinks map[uint32]string, def string, err error) {
	if _, def, err = p.serverInfo(ctx); err != nil {
		return
	}
	if sinks, err = p.sinks(ctx); err != nil {
		return
	}
	r, err := p.conn.call(ctx, paCmdGetSinkInputInfoList, nil)
	if err != nil {
		return
	}
	for len(r.b) > 0 && r.err == nil {
		inputs = append(inputs, r.input())
	}
	err = r.err
	return
}

// move moves streams. One that has ended, or that was opened so that it
// cannot be moved, stays as it is.
func (p *paCapture) move(ctx context.Context, moves []paMove) error {
	for _, m := range moves {
		var w paWriter
		w.u32(m.input)
		w.u32(paInvalid) // sink by name
		w.str(m.sink)
		_, err := p.conn.call(ctx, paCmdMoveSinkInput, w.b)
		if err != nil && !errors.As(err, new(paError)) {
			return err
		}
	}
	return nil
}

// route moves what should move.
func (p *paCapture) route(ctx context.Context) error {
	inputs, sinks, def, err := p.state(ctx)
	if err != nil {
		return err
	}
	moves := p.routes.plan(inputs, sinks, def)
	p.out.silence(p.routes.mixed)
	if len(moves) > 0 {
		// PipeWire can lose a move, and then nothing changes: look again.
		time.AfterFunc(captureAgain, func() {
			select {
			case p.changed <- struct{}{}:
			default:
			}
		})
	}
	return p.move(ctx, moves)
}

// watch routes the streams that come later, until close.
func (p *paCapture) watch() {
	defer close(p.done)
	for {
		select {
		case <-p.quit:
			return
		case <-p.changed:
		}
		ctx, cancel := context.WithTimeout(context.Background(), captureWait)
		// A lost connection ends the Capture by onEnd.
		p.route(ctx)
		cancel()
	}
}

// close moves the streams back and removes the sink.
func (p *paCapture) close() error {
	close(p.quit)
	<-p.done
	ctx, cancel := context.WithTimeout(context.Background(), captureWait)
	defer cancel()
	inputs, sinks, def, err := p.state(ctx)
	if err == nil {
		err = p.move(ctx, p.routes.restore(inputs, sinks, def))
	}
	// A server that is gone has nothing left to put back.
	gone := p.conn.ended()
	p.release()
	p.conn.close()
	if err != nil && !gone {
		return fmt.Errorf("sound: giving the sound back: %w", err)
	}
	return nil
}
