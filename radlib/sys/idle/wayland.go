//go:build unix && !darwin

package idle

// The ext-idle-notify-v1 protocol, spoken on a connection of its own: KDE
// Plasma, Sway, Hyprland and other Wayland compositors tell nobody how
// long the user has been idle, but each says when a given time without
// input has passed and when input comes again.

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	notifierIface = "ext_idle_notifier_v1"

	wlDisplay  = 1
	wlRegistry = 2 // the ids this client gives its objects
	wlCallback = 3
	wlSeat     = 4
	wlNotifier = 5
	wlNotify   = 6
	wlBound    = 7
)

// waylandIdle is an idle notification of the compositor.
type waylandIdle struct {
	conn net.Conn
	// changed receives after each idled or resumed event, and when the
	// connection ends.
	changed chan struct{}

	mu    sync.Mutex
	since time.Time // when idled came; zero while the user is active
	dead  bool
}

// waylandSocket returns the compositor's socket, or "" in a session
// without Wayland.
func waylandSocket() string {
	name := os.Getenv("WAYLAND_DISPLAY")
	if name == "" {
		// libwayland's default, but only in a session that says it is
		// Wayland: under X11 the socket may be another session's.
		if os.Getenv("XDG_SESSION_TYPE") != "wayland" {
			return ""
		}
		name = "wayland-0"
	}
	if filepath.IsAbs(name) {
		return name
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Join(dir, name)
}

// dialWaylandIdle asks the compositor to say when the user has been idle
// for threshold, and to send on changed when that or its end comes.
func dialWaylandIdle(ctx context.Context, threshold time.Duration, changed chan struct{}) (*waylandIdle, error) {
	path := waylandSocket()
	if path == "" {
		return nil, ErrUnsupported
	}
	// A compositor that accepts and never answers is given 2 seconds.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	since, err := setupWaylandIdle(conn, threshold)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if !stop() {
		conn.Close()
		return nil, ctx.Err()
	}
	conn.SetDeadline(time.Time{})
	w := &waylandIdle{conn: conn, changed: changed, since: since}
	go w.read()
	return w, nil
}

// setupWaylandIdle asks for the notification and returns once the
// compositor has taken the request: ErrUnsupported when it has no such
// notifications or refuses this one. since is set if the user went idle
// meanwhile.
func setupWaylandIdle(conn net.Conn, threshold time.Duration) (since time.Time, err error) {
	// wl_display.get_registry and sync: the globals, then done.
	req := wlMessage(nil, wlDisplay, 1, wlUint(wlRegistry))
	req = wlMessage(req, wlDisplay, 0, wlUint(wlCallback))
	if _, err := conn.Write(req); err != nil {
		return since, err
	}
	var seat, notifier, version uint32
	for {
		obj, op, args, err := wlRead(conn)
		if err != nil {
			return since, err
		}
		if obj == wlCallback {
			break
		}
		if obj == wlDisplay && op == 0 {
			return since, errors.New("idle: wayland protocol error")
		}
		if obj != wlRegistry || op != 0 || len(args) < 8 {
			continue
		}
		name := binary.NativeEndian.Uint32(args)
		n := int(binary.NativeEndian.Uint32(args[4:]))
		end := 8 + (n+3)&^3
		if n < 1 || n > len(args) || end+4 > len(args) {
			continue
		}
		switch iface := string(args[8 : 8+n-1]); {
		case iface == "wl_seat" && seat == 0:
			seat = name
		case iface == notifierIface:
			notifier = name
			version = min(binary.NativeEndian.Uint32(args[end:]), 2)
		}
	}
	if seat == 0 || notifier == 0 {
		return since, ErrUnsupported
	}
	ms := max(min(threshold.Milliseconds(), math.MaxUint32), 1)
	// Version 2 can leave idle inhibitors out: a video playing does not
	// make an absent user present.
	get := uint16(1) // get_idle_notification
	if version >= 2 {
		get = 2 // get_input_idle_notification
	}
	bind := func(b []byte, name uint32, iface string, v, id uint32) []byte {
		return wlMessage(b, wlRegistry, 0, wlUint(name), wlString(iface), wlUint(v), wlUint(id))
	}
	req = bind(nil, seat, "wl_seat", 1, wlSeat)
	req = bind(req, notifier, notifierIface, version, wlNotifier)
	req = wlMessage(req, wlNotifier, get, wlUint(wlNotify), wlUint(uint32(ms)), wlUint(wlSeat))
	// A second sync: a compositor that will not have the requests above
	// says so, or hangs up, before it answers this.
	req = wlMessage(req, wlDisplay, 0, wlUint(wlBound))
	if _, err := conn.Write(req); err != nil {
		return since, refused(err)
	}
	for {
		obj, op, _, err := wlRead(conn)
		switch {
		case err != nil:
			return since, refused(err)
		case obj == wlDisplay && op == 0:
			return since, ErrUnsupported
		case obj == wlBound:
			return since, nil
		case obj == wlNotify && op == 0:
			since = time.Now()
		case obj == wlNotify && op == 1:
			since = time.Time{}
		}
	}
}

// refused is what err, from a connection that has just asked for the
// notification, means: ErrUnsupported, unless the compositor was merely
// too slow.
func refused(err error) error {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return err
	}
	return ErrUnsupported
}

func (w *waylandIdle) read() {
	for {
		obj, op, _, err := wlRead(w.conn)
		if err != nil || (obj == wlDisplay && op == 0) {
			w.mu.Lock()
			w.since, w.dead = time.Time{}, true
			w.mu.Unlock()
			w.conn.Close()
			w.signal()
			return
		}
		if obj != wlNotify || op > 1 {
			continue
		}
		w.mu.Lock()
		if op == 0 { // idled
			w.since = time.Now()
		} else { // resumed
			w.since = time.Time{}
		}
		w.mu.Unlock()
		w.signal()
	}
}

func (w *waylandIdle) signal() {
	select {
	case w.changed <- struct{}{}:
	default:
	}
}

// state returns how long past the threshold the user has been idle, and
// false once the connection has ended.
func (w *waylandIdle) state() (past time.Duration, idle, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.since.IsZero() {
		return 0, false, !w.dead
	}
	return time.Since(w.since), true, true
}

func (w *waylandIdle) close() { w.conn.Close() }

// wlMessage appends a request to b.
func wlMessage(b []byte, obj uint32, opcode uint16, args ...[]byte) []byte {
	n := 8
	for _, a := range args {
		n += len(a)
	}
	b = binary.NativeEndian.AppendUint32(b, obj)
	b = binary.NativeEndian.AppendUint32(b, uint32(n)<<16|uint32(opcode))
	for _, a := range args {
		b = append(b, a...)
	}
	return b
}

func wlUint(v uint32) []byte { return binary.NativeEndian.AppendUint32(nil, v) }

// wlString encodes a string argument: its length with the final NUL, the
// bytes, and padding to 4 bytes.
func wlString(s string) []byte {
	b := binary.NativeEndian.AppendUint32(nil, uint32(len(s)+1))
	b = append(b, s...)
	return append(b, make([]byte, 4-len(s)%4)...)
}

// wlRead reads one event.
func wlRead(r io.Reader) (obj uint32, opcode uint16, args []byte, err error) {
	var h [8]byte
	if _, err = io.ReadFull(r, h[:]); err != nil {
		return
	}
	obj = binary.NativeEndian.Uint32(h[:])
	w := binary.NativeEndian.Uint32(h[4:])
	opcode, n := uint16(w), int(w>>16)
	if n < 8 {
		err = errors.New("idle: bad wayland message")
		return
	}
	args = make([]byte, n-8)
	_, err = io.ReadFull(r, args)
	return
}
