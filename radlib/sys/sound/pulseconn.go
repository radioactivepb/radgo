//go:build unix && !darwin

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

// paMaxPacket bounds a control packet from the server, as the servers
// bound theirs. The list of all devices is the only large one.
const paMaxPacket = 16 << 20

// paWriteTimeout ends a write to a server that does not read. The program
// never sends more than the server asked for, so this means it hangs.
const paWriteTimeout = 5 * time.Second

// paConn is one connection to the sound server.
type paConn struct {
	c       net.Conn
	version uint32

	wmu  sync.Mutex
	wbuf []byte

	mu      sync.Mutex
	tag     uint32
	pending map[uint32]func(*paReader, error)
	err     error

	// onEvent gets the packets that are not replies. It runs on the
	// reading goroutine, like the handlers of the replies, so both see
	// the packets in the server's order.
	onEvent func(cmd uint32, r *paReader)
	// onData gets the samples of a record stream, on the reading
	// goroutine. The slice is used again for the next ones.
	onData func([]byte)
	// onEnd is called once when a connection that let the program in ends.
	// Set under mu once the login is over: paStart.
	onEnd func(error)
}

// paAddress is one place to look for the server.
type paAddress struct{ network, addr string }

// paAddresses lists where the server may be, from the environment.
func paAddresses(getenv func(string) string, uid int) []paAddress {
	if s := getenv("PULSE_SERVER"); s != "" {
		var out []paAddress
		for _, f := range strings.Fields(s) {
			if strings.HasPrefix(f, "{") {
				// "{machine}address": only for that machine. An address
				// that does not answer is passed over anyway.
				i := strings.IndexByte(f, '}')
				if i < 0 {
					continue
				}
				f = f[i+1:]
			}
			network, tcp := "tcp", ""
			switch {
			case strings.HasPrefix(f, "unix:"):
				out = append(out, paAddress{"unix", f[len("unix:"):]})
				continue
			case strings.HasPrefix(f, "/"):
				out = append(out, paAddress{"unix", f})
				continue
			case strings.HasPrefix(f, "tcp4:"):
				network, tcp = "tcp4", f[len("tcp4:"):]
			case strings.HasPrefix(f, "tcp6:"):
				network, tcp = "tcp6", f[len("tcp6:"):]
			default:
				tcp = strings.TrimPrefix(f, "tcp:")
			}
			if tcp == "" {
				continue
			}
			if _, _, err := net.SplitHostPort(tcp); err != nil {
				tcp = net.JoinHostPort(strings.Trim(tcp, "[]"), "4713")
			}
			out = append(out, paAddress{network, tcp})
		}
		return out
	}
	var out []paAddress
	add := func(p string) {
		a := paAddress{"unix", p}
		for _, o := range out {
			if o == a {
				return
			}
		}
		out = append(out, a)
	}
	if d := getenv("PULSE_RUNTIME_PATH"); d != "" {
		add(filepath.Join(d, "native"))
	}
	if d := getenv("XDG_RUNTIME_DIR"); d != "" {
		add(filepath.Join(d, "pulse", "native"))
	}
	add(filepath.Join("/run/user", strconv.Itoa(uid), "pulse", "native"))
	add("/run/pulse/native")
	add("/var/run/pulse/native")
	return out
}

// paCookie reads the key that lets a client in where its user ID does
// not. Without one it is all zeros, as libpulse sends it.
func paCookie(getenv func(string) string) []byte {
	var paths []string
	if p := getenv("PULSE_COOKIE"); p != "" {
		paths = append(paths, p)
	}
	home := getenv("HOME")
	if d := getenv("XDG_CONFIG_HOME"); d != "" {
		paths = append(paths, filepath.Join(d, "pulse", "cookie"))
	} else if home != "" {
		paths = append(paths, filepath.Join(home, ".config", "pulse", "cookie"))
	}
	if home != "" {
		paths = append(paths, filepath.Join(home, ".pulse-cookie"))
	}
	cookie := make([]byte, paCookieLen)
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		st, err := f.Stat()
		if err == nil && st.Mode().IsRegular() {
			_, err = io.ReadFull(f, cookie)
		}
		f.Close()
		if err == nil && st.Mode().IsRegular() {
			return cookie
		}
		clear(cookie)
	}
	return cookie
}

// paDial connects to the first server that lets the program in. setup
// runs before anything is read, to set onEvent and onEnd.
func paDial(ctx context.Context, name string, setup func(*paConn)) (*paConn, error) {
	var first error
	for _, a := range paAddresses(os.Getenv, os.Getuid()) {
		c, err := (&net.Dialer{}).DialContext(ctx, a.network, a.addr)
		if err == nil {
			var p *paConn
			p, err = paStart(ctx, c, name, setup)
			if err == nil {
				return p, nil
			}
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("sound: connecting to the sound server: %w", ctx.Err())
		}
		// A server that answers and refuses says more than one that is
		// not there.
		if first == nil || errors.As(err, new(paError)) && !errors.As(first, new(paError)) {
			first = err
		}
	}
	if first == nil {
		first = errors.New("no server in PULSE_SERVER")
	}
	return nil, fmt.Errorf("%w: no sound server: %w", ErrNoDevice, first)
}

// paStart logs in on c, and closes it on failure.
func paStart(ctx context.Context, c net.Conn, name string, setup func(*paConn)) (*paConn, error) {
	p := &paConn{c: c, pending: map[uint32]func(*paReader, error){},
		onEvent: func(uint32, *paReader) {}, onEnd: func(error) {}}
	if setup != nil {
		setup(p)
	}
	// The end of a connection that does not let the program in is not the
	// caller's: paDial goes on to the next server.
	onEnd := p.onEnd
	p.onEnd = func(error) {}
	go p.readLoop()
	err := func() error {
		var w paWriter
		w.u32(paVersion)
		w.arbitrary(paCookie(os.Getenv))
		r, err := p.call(ctx, paCmdAuth, w.b)
		if err != nil {
			return err
		}
		// The upper half holds flags about shared memory.
		p.version = min(r.u32()&0xFFFF, paVersion)
		if r.err != nil {
			return r.err
		}
		if p.version < paMinVersion {
			return fmt.Errorf("the sound server speaks protocol version %d, %d is needed", p.version, paMinVersion)
		}
		exe, _ := os.Executable()
		w = paWriter{}
		w.proplist("application.name", name,
			"application.process.id", strconv.Itoa(os.Getpid()),
			"application.process.binary", filepath.Base(exe),
			"application.language", "")
		_, err = p.call(ctx, paCmdSetClientName, w.b)
		return err
	}()
	if err == nil {
		p.mu.Lock()
		if err = p.err; err == nil {
			p.onEnd = onEnd
		}
		p.mu.Unlock()
	}
	if err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

// ended reports whether the connection is over.
func (p *paConn) ended() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err != nil
}

// close ends the connection.
func (p *paConn) close() { p.fail(net.ErrClosed) }

// fail ends the connection because of err.
func (p *paConn) fail(err error) {
	p.mu.Lock()
	if p.err != nil {
		p.mu.Unlock()
		return
	}
	p.err = err
	pending := p.pending
	p.pending = nil
	onEnd := p.onEnd
	p.mu.Unlock()
	p.c.Close()
	for _, h := range pending {
		h(nil, err)
	}
	onEnd(err)
}

// send sends a command. done, if not nil, runs with the reply on the
// reading goroutine, or with the error of a connection that ended.
func (p *paConn) send(cmd uint32, body []byte, done func(*paReader, error)) (tag uint32, err error) {
	p.mu.Lock()
	if p.err != nil {
		err := p.err
		p.mu.Unlock()
		return 0, err
	}
	tag = p.tag
	p.tag++
	if done != nil {
		p.pending[tag] = done
	}
	p.mu.Unlock()
	w := paWriter{b: make([]byte, 0, 10+len(body))}
	w.u32(cmd)
	w.u32(tag)
	w.b = append(w.b, body...)
	return tag, p.packet(paInvalid, w.b)
}

// packet writes one packet. A failure ends the connection.
func (p *paConn) packet(channel uint32, body []byte) error {
	p.wmu.Lock()
	b := binary.BigEndian.AppendUint32(p.wbuf[:0], uint32(len(body)))
	b = binary.BigEndian.AppendUint32(b, channel)
	b = append(b, make([]byte, 12)...) // offset 0, relative to the write position
	b = append(b, body...)
	p.wbuf = b
	p.c.SetWriteDeadline(time.Now().Add(paWriteTimeout))
	var err error
	if p.version == 0 { // the login
		_, err = writeWithCreds(p.c, b)
	} else {
		_, err = p.c.Write(b)
	}
	p.wmu.Unlock()
	if err != nil {
		p.fail(err)
	}
	return err
}

// forget drops the handler of a reply that nobody waits for any more.
func (p *paConn) forget(tag uint32) {
	p.mu.Lock()
	delete(p.pending, tag)
	p.mu.Unlock()
}

// call sends a command and waits for the reply.
func (p *paConn) call(ctx context.Context, cmd uint32, body []byte) (*paReader, error) {
	type result struct {
		r   *paReader
		err error
	}
	ch := make(chan result, 1)
	tag, err := p.send(cmd, body, func(r *paReader, err error) { ch <- result{r, err} })
	if err != nil {
		return nil, err
	}
	select {
	case res := <-ch:
		return res.r, res.err
	case <-ctx.Done():
		p.forget(tag)
		return nil, ctx.Err()
	}
}

// readLoop hands out what the server sends until the connection ends.
func (p *paConn) readLoop() {
	br := bufio.NewReader(p.c)
	var d [paDescriptorSize]byte
	var data []byte
	for {
		if _, err := io.ReadFull(br, d[:]); err != nil {
			p.fail(err)
			return
		}
		n := binary.BigEndian.Uint32(d[:])
		channel := binary.BigEndian.Uint32(d[4:])
		flags := binary.BigEndian.Uint32(d[16:])
		if n > paMaxPacket {
			p.fail(fmt.Errorf("%w: %d bytes", errPacket, n))
			return
		}
		if channel != paInvalid && flags == 0 && p.onData != nil {
			if int(n) > cap(data) {
				data = make([]byte, n)
			}
			if _, err := io.ReadFull(br, data[:n]); err != nil {
				p.fail(err)
				return
			}
			p.onData(data[:n])
			continue
		}
		if channel != paInvalid || flags != 0 {
			// Samples or shared memory, which were not asked for.
			if _, err := io.CopyN(io.Discard, br, int64(n)); err != nil {
				p.fail(err)
				return
			}
			continue
		}
		// Grown while it is read: n is only a promise.
		body, err := io.ReadAll(io.LimitReader(br, int64(n)))
		if err == nil && len(body) < int(n) {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			p.fail(err)
			return
		}
		r := &paReader{b: body}
		cmd, tag := r.u32(), r.u32()
		if r.err != nil {
			p.fail(r.err)
			return
		}
		if cmd != paCmdReply && cmd != paCmdError {
			p.onEvent(cmd, r)
			continue
		}
		p.mu.Lock()
		h := p.pending[tag]
		delete(p.pending, tag)
		p.mu.Unlock()
		if cmd == paCmdError {
			e := paError(r.u32())
			if h != nil {
				h(nil, e)
			}
		} else if h != nil {
			h(r, nil)
		}
	}
}
