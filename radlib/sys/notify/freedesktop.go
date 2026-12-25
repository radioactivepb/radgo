//go:build unix && !darwin

package notify

import (
	"context"
	"errors"
	"image"
	"image/draw"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/sandbox"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const (
	fdName  = "org.freedesktop.Notifications"
	fdPath  = "/org/freedesktop/Notifications"
	fdIface = "org.freedesktop.Notifications"
)

// open tries the backends; see New for the bounds. Each attempt gets its
// own ctx from attempt.
func open(ctx context.Context, o Options, emit func(Event)) (backend, Backend, error) {
	try := func(f func(context.Context, Options, func(Event)) (backend, Backend, error)) (backend, Backend, error) {
		actx, cancel := attempt(ctx, o)
		defer cancel()
		return f(actx, o, emit)
	}
	switch o.Backend {
	case Freedesktop:
		return try(openFreedesktop)
	case Portal:
		return try(openPortal)
	case "":
	default:
		return nil, "", ErrUnavailable
	}
	if sandbox.Any() { // the portal is the supported way there
		if b, kind, err := try(openPortal); err == nil {
			return b, kind, nil
		}
	}
	b, kind, err := try(openFreedesktop)
	if err == nil {
		return b, kind, nil
	}
	if b, kind, err2 := try(openPortal); err2 == nil {
		return b, kind, nil
	}
	return nil, "", err
}

type freedesktop struct {
	bus  *dbus.Client
	o    Options
	emit func(Event)
	stop []func()

	mu     sync.Mutex
	server map[string]uint32 // our ID -> server ID
	ours   map[uint32]string // server ID -> our ID
	tokens map[uint32]string // activation tokens waiting for their action
	// sending is how many Notify calls run, and early what was closed
	// meanwhile that is not in ours: it may be theirs, as a server that
	// shows nothing now (do not disturb) closes at once.
	sending int
	early   map[uint32]CloseReason
}

func openFreedesktop(ctx context.Context, o Options, emit func(Event)) (backend, Backend, error) {
	bus, err := dbus.SessionClientContext(ctx)
	if err != nil {
		return nil, "", ErrUnavailable
	}
	f := &freedesktop{bus: bus, o: o, emit: emit, server: map[string]uint32{}, ours: map[uint32]string{}, tokens: map[uint32]string{}, early: map[uint32]CloseReason{}}
	// The server is usually started on demand; GetCapabilities starts it
	// and tells us it works.
	cctx, cancel := bound(ctx, o.CallTimeout)
	_, err = f.capabilities(cctx)
	cancel()
	if err != nil {
		bus.Close()
		return nil, "", ErrUnavailable
	}
	for member, h := range map[string]func(*dbus.Message){
		"ActionInvoked":      f.onAction,
		"NotificationClosed": f.onClosed,
		"ActivationToken":    f.onToken,
	} {
		sctx, cancel := bound(ctx, o.CallTimeout)
		stop, err := bus.Subscribe(sctx, dbus.Match{Sender: fdName, Path: fdPath, Iface: fdIface, Member: member}, h)
		cancel()
		if err != nil {
			bus.Close()
			return nil, "", err
		}
		f.stop = append(f.stop, stop)
	}
	sctx, cancel := bound(ctx, o.CallTimeout)
	stop, err := bus.Subscribe(sctx, dbus.Match{Sender: "org.freedesktop.DBus", Iface: "org.freedesktop.DBus", Member: "NameOwnerChanged", Arg0: fdName}, f.onOwner)
	cancel()
	if err != nil {
		bus.Close()
		return nil, "", err
	}
	f.stop = append(f.stop, stop)
	return f, Freedesktop, nil
}

// onOwner hears that the server went away, as when the desktop's panel
// restarts, or that another took its place. Its notifications are gone, and
// the next server gives their numbers to others, also of other programs:
// one must not be replaced or withdrawn by a number of the old server.
func (f *freedesktop) onOwner(m *dbus.Message) {
	vs, err := m.Values()
	if err != nil || len(vs) != 3 {
		return
	}
	if old, _ := vs[1].(string); old == "" {
		return // nothing was shown before
	}
	f.mu.Lock()
	ids := slices.Sorted(maps.Values(f.ours))
	clear(f.server)
	clear(f.ours)
	clear(f.tokens)
	clear(f.early)
	f.mu.Unlock()
	for _, id := range ids {
		f.emit(Event{ID: id, Closed: true, Reason: ClosedUnknown})
	}
}

func (f *freedesktop) onAction(m *dbus.Message) {
	vs, err := m.Values()
	if err != nil || len(vs) != 2 {
		return
	}
	sid, _ := vs[0].(uint32)
	action, _ := vs[1].(string)
	f.mu.Lock()
	id, ok := f.ours[sid]
	tok := f.tokens[sid]
	delete(f.tokens, sid)
	f.mu.Unlock()
	if ok {
		f.emit(Event{ID: id, Action: action, ActivationToken: tok})
	}
}

func (f *freedesktop) onToken(m *dbus.Message) {
	vs, err := m.Values()
	if err != nil || len(vs) != 2 {
		return
	}
	sid, _ := vs[0].(uint32)
	tok, _ := vs[1].(string)
	f.mu.Lock()
	if _, ok := f.ours[sid]; ok {
		f.tokens[sid] = tok
	}
	f.mu.Unlock()
}

func (f *freedesktop) onClosed(m *dbus.Message) {
	vs, err := m.Values()
	if err != nil || len(vs) != 2 {
		return
	}
	sid, _ := vs[0].(uint32)
	reason, _ := vs[1].(uint32)
	f.mu.Lock()
	id, ok := f.ours[sid]
	if ok {
		delete(f.ours, sid)
		delete(f.tokens, sid)
		if f.server[id] == sid {
			delete(f.server, id)
		}
	} else if f.sending > 0 {
		f.early[sid] = CloseReason(reason)
	}
	f.mu.Unlock()
	if ok {
		f.emit(Event{ID: id, Closed: true, Reason: CloseReason(reason)})
	}
}

func (f *freedesktop) send(ctx context.Context, id string, n *Notification) error {
	actions := []string{}
	for _, a := range n.Actions {
		actions = append(actions, a.ID, a.Label)
	}
	hints := map[string]any{"urgency": byte(urgencyByte(n.Urgency))}
	if f.o.DesktopEntry != "" {
		hints["desktop-entry"] = f.o.DesktopEntry
	}
	if n.Category != "" {
		hints["category"] = n.Category
	}
	if n.Sound != "" {
		hints["sound-name"] = n.Sound
	}
	if n.Silent {
		hints["suppress-sound"] = true
	}
	if n.Transient {
		hints["transient"] = true
	}
	if n.Image != nil {
		hints["image-data"] = dbus.Variant{Sig: "(iiibiiay)", Value: imageData(n.Image)}
	}
	icon := n.Icon
	if icon == "" {
		icon = f.o.AppIcon
	}
	if len(icon) > 0 && icon[0] == '/' {
		// A file: URI, escaped: servers unescape it, so "%", "#" and
		// "?" in a path must not be passed raw.
		icon = (&url.URL{Scheme: "file", Path: icon}).String()
	}
	timeout := int32(-1)
	switch {
	case n.Timeout < 0:
		timeout = 0
	case n.Timeout > 0:
		// Rounded up: under a millisecond would be 0, which means
		// "until dismissed".
		ms := n.Timeout.Milliseconds()
		if n.Timeout%time.Millisecond != 0 {
			ms++
		}
		timeout = int32(min(ms, 1<<31-1))
	}
	body, err := f.plainBody(ctx, n.Body)
	if err != nil {
		return err
	}
	f.mu.Lock()
	replaces := f.server[id]
	f.sending++
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		if f.sending--; f.sending == 0 {
			clear(f.early)
		}
		f.mu.Unlock()
	}()
	vs, err := f.bus.Call(ctx, fdName, fdPath, fdIface, "Notify", "susssasa{sv}i",
		f.o.AppName, replaces, icon, n.Title, body, actions, hints, timeout)
	if err != nil {
		return err
	}
	if len(vs) != 1 {
		return errBadReply
	}
	sid, _ := vs[0].(uint32)
	f.mu.Lock()
	if replaces != 0 && replaces != sid {
		delete(f.ours, replaces)
		delete(f.tokens, replaces)
	}
	reason, closed := f.early[sid]
	if closed {
		delete(f.early, sid)
		delete(f.server, id)
	} else {
		f.server[id] = sid
		f.ours[sid] = id
	}
	f.mu.Unlock()
	if closed {
		f.emit(Event{ID: id, Closed: true, Reason: reason})
	}
	return nil
}

// errBadReply is returned when the server's reply does not have the
// method's one value.
var errBadReply = errors.New("notify: bad reply from the notification server")

var escapeMarkup = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// plainBody is body as the server shows it unchanged: escaped if it reads
// markup. The server is asked each time, as another one may have taken its
// place since, but only about a body that can hold markup. If it does not
// answer, the notification is not sent: it could be read as markup.
func (f *freedesktop) plainBody(ctx context.Context, body string) (string, error) {
	if !strings.ContainsAny(body, "&<>") {
		return body, nil
	}
	caps, err := f.capabilities(ctx)
	if err != nil {
		return "", err
	}
	if slices.Contains(caps, "body-markup") {
		body = escapeMarkup.Replace(body)
	}
	return body, nil
}

func urgencyByte(u Urgency) byte {
	switch u {
	case Low:
		return 0
	case Critical:
		return 2
	}
	return 1
}

// imageData converts an image to the image-data hint: width, height,
// rowstride, has alpha, bits per sample, channels, RGBA bytes (not
// premultiplied).
func imageData(img image.Image) []any {
	b := img.Bounds()
	nrgba, ok := img.(*image.NRGBA)
	if !ok || nrgba.Rect.Min != (image.Point{}) || nrgba.Stride != 4*b.Dx() {
		nrgba = image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(nrgba, nrgba.Rect, img, b.Min, draw.Src)
	}
	return []any{int32(b.Dx()), int32(b.Dy()), int32(nrgba.Stride), true, int32(8), int32(4), nrgba.Pix}
}

func (f *freedesktop) withdraw(ctx context.Context, id string) error {
	f.mu.Lock()
	sid, ok := f.server[id]
	f.mu.Unlock()
	if !ok {
		return ErrUnknownID
	}
	_, err := f.bus.Call(ctx, fdName, fdPath, fdIface, "CloseNotification", "u", sid)
	return err
}

func (f *freedesktop) capabilities(ctx context.Context) ([]string, error) {
	vs, err := f.bus.Call(ctx, fdName, fdPath, fdIface, "GetCapabilities", "")
	if err != nil {
		return nil, err
	}
	if len(vs) != 1 {
		return nil, errBadReply
	}
	caps, ok := vs[0].([]string)
	if !ok {
		return nil, errBadReply
	}
	return caps, nil
}

func (f *freedesktop) close() error {
	for _, s := range f.stop {
		s()
	}
	return f.bus.Close()
}
