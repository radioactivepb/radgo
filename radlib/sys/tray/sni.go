//go:build unix && !darwin

package tray

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const (
	itemPath     = "/StatusNotifierItem"
	menuPath     = "/MenuBar"
	itemIface    = "org.kde.StatusNotifierItem"
	menuIface    = "com.canonical.dbusmenu"
	watcherName  = "org.kde.StatusNotifierWatcher"
	watcherPath  = "/StatusNotifierWatcher"
	watcherIface = "org.kde.StatusNotifierWatcher"
)

// defaultSetupTimeout is how long New waits for the session bus and the
// watcher when its context has no deadline. Tests shorten it.
var defaultSetupTimeout = 5 * time.Second

// hostRetry is the first pause, and hostRetryMax the longest, between
// looks at a watcher that has no host yet (Options.WaitForHost). A
// watcher says when a host registers, but not when it has only just
// taken its name and cannot answer. Tests change them.
var hostRetry, hostRetryMax = 100 * time.Millisecond, 2 * time.Second

// errNameNoReply says that the destination went away without a reply.
const errNameNoReply = "org.freedesktop.DBus.Error.NoReply"

// openWait is how long after an AboutToShow the "opened" event may take
// before the menu counts as never opened. Tests shorten it.
var openWait = time.Second

var instances atomic.Uint32

// Tray is an item in the system tray. Its methods may be called from any
// goroutine.
type Tray struct {
	bus     *dbus.Client
	name    string
	stopObs func()

	mu       sync.Mutex
	o        Options
	pixmap   []any // IconPixmap value
	imageSet bool  // by SetImage: Options.Icon is not shown
	attnPix  []any
	revision uint32
	nodes    map[int32]*node
	nextID   int32 // last menu item id given out; never reset, see newTree
	root     *node
	old      replaced[int32, *node] // the items of earlier menus, for click
	closed   bool
	// fetched is the revision a host last got from GetLayout.
	fetched uint32
	// menuState says whether a host shows the menu, and pending is the
	// menu to show once it no longer does (nil: none).
	menuState menuState
	pending   *menuTree
	// echo asks for a LayoutUpdated when the host next gets the layout:
	// see aboutToShow.
	echo bool
	// menuWait runs from an AboutToShow until "opened" comes, and
	// menuWaits numbers these waits.
	menuWait  *time.Timer
	menuWaits uint64

	// menuMu is held while OnMenu runs, so that its calls take turns.
	// It is not mu: OnMenu calls SetMenu.
	menuMu   sync.Mutex
	menuOpen bool // what OnMenu was last given

	// While New waits for a host (Options.WaitForHost), waiting is set,
	// a new watcher is left to New, and wake tells New to look again.
	// watchers counts the watchers that appeared.
	waiting  atomic.Bool
	watchers atomic.Uint32
	wake     chan struct{}

	// setMu is held while SetMenu changes the menu and tells the host, so
	// that the host hears of changes in their order. It is taken before mu.
	setMu sync.Mutex
}

// menuState is what a host does with the menu.
type menuState uint8

const (
	menuClosed  menuState = iota
	menuAsked             // OnMenu(true) runs, the host waits for AboutToShow's answer
	menuOpening           // OnMenu(true) runs after an "opened"
	menuShown             // the menu is open, or about to be
)

// menuTree is a menu's items as nodes, by id and from the root.
type menuTree struct {
	root  *node
	nodes map[int32]*node
}

// node is the tray's copy of a menu item.
type node struct {
	id       int32
	item     MenuItem
	children []*node
	parent   *node
	png      []byte // item.Image encoded once, for icon-data
}

// New shows an item in the tray. A nil o means all defaults. New keeps
// a copy of *o; changing it afterwards has no effect. ctx bounds the
// registration calls on the session bus; cancel it or give it a
// deadline to stop a missing or stuck watcher from blocking New. When
// ctx has no deadline, such as context.Background(), New still stops
// after 5 seconds, so a watcher that accepts the registration but never
// replies cannot hang it; a deadline on ctx replaces that bound,
// longer or shorter. The bound covers the whole of New, including the
// dial of the session bus, which ctx also cancels. If ctx is canceled or
// expires, New returns an error wrapping ctx.Err(), not ErrUnavailable.
//
// With Options.WaitForHost, New waits for the watcher and a host, the 5
// seconds do not apply, and a ctx that ends during the wait gives an
// error wrapping both ErrUnavailable and ctx.Err().
func New(ctx context.Context, o *Options) (tr *Tray, err error) {
	if o == nil {
		o = &Options{}
	}
	if o.WaitForHost {
		defer func() { err = unavailableAfterWait(ctx, err) }()
	}
	if _, ok := ctx.Deadline(); !ok && !o.WaitForHost {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultSetupTimeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("tray: %w", err)
	}
	bus, err := dbus.SessionClientContext(ctx)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, fmt.Errorf("tray: %w", cerr)
		}
		return nil, ErrUnavailable
	}
	t := &Tray{bus: bus, o: *o}
	t.pixmap = pixmapOf(o.Image)
	t.attnPix = pixmapOf(o.AttentionImage)
	t.showTree(t.newTree(o.Menu))
	if o.WaitForHost {
		t.waiting.Store(true)
		t.wake = make(chan struct{}, 1)
	}
	bus.Export(itemPath, itemIface, t.itemInterface())
	bus.Export(menuPath, menuIface, t.menuInterface())

	t.name = fmt.Sprintf("org.kde.StatusNotifierItem-%d-%d", os.Getpid(), instances.Add(1))
	// Another program may own the name (Flatpak apps often share a PID),
	// or the sandbox may refuse it: the watcher takes the connection's
	// own name as well.
	if r, err := bus.RequestName(ctx, t.name, dbus.NameFlagDoNotQueue); err != nil || r != dbus.NameReplyPrimaryOwner {
		if cerr := ctx.Err(); cerr != nil {
			bus.Close()
			return nil, fmt.Errorf("tray: %w", cerr)
		}
		t.name = bus.Name()
	}
	// Register again whenever a (new) watcher appears, as when the
	// panel restarts.
	t.stopObs, err = bus.Subscribe(ctx, dbus.Match{Sender: "org.freedesktop.DBus", Iface: "org.freedesktop.DBus", Member: "NameOwnerChanged", Arg0: watcherName}, func(m *dbus.Message) {
		vs, _ := m.Values()
		if len(vs) == 3 && vs[2] != "" {
			// The panel that showed the menu may be gone with its "closed".
			t.menuEvent("closed")
			// Count before looking at waiting: see waitRegister.
			t.watchers.Add(1)
			if t.waiting.Load() {
				t.poke()
				return
			}
			if seen := t.watchers.Load(); t.tryRegister() != nil {
				go t.reregister(seen)
			}
		}
	})
	if err != nil {
		bus.Close()
		return nil, err
	}
	register := t.register
	if o.WaitForHost {
		register = t.waitRegister
	}
	if err := register(ctx); err != nil {
		t.Close()
		if dbus.NoService(err) {
			return nil, ErrUnavailable
		}
		return nil, err
	}
	return t, nil
}

func (t *Tray) register(ctx context.Context) error {
	_, err := t.bus.Call(ctx, watcherName, watcherPath, watcherIface, "RegisterStatusNotifierItem", "s", t.name)
	return err
}

func (t *Tray) tryRegister() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return t.register(ctx)
}

// reregister tries again after a new watcher refused or did not answer: a
// panel may take the watcher's name before it serves it. It gives up when
// another watcher has come, which gets a try of its own, or the tray is
// closed.
func (t *Tray) reregister(seen uint32) {
	delay := hostRetry
	for range reregisterTries {
		select {
		case <-time.After(delay):
		case <-t.bus.Done():
			return
		}
		delay = min(2*delay, hostRetryMax)
		if t.watchers.Load() != seen || t.tryRegister() == nil {
			return
		}
	}
}

// reregisterTries bounds reregister.
const reregisterTries = 8

// waitRegister registers the item once a watcher with a host is there.
func (t *Tray) waitRegister(ctx context.Context) error {
	// New already follows the watcher's name. With this subscription
	// too, made before the first look, a watcher or host that comes
	// between a look and the wait is not missed.
	stop, err := t.bus.Subscribe(ctx, dbus.Match{Sender: watcherName, Path: watcherPath, Iface: watcherIface, Member: "StatusNotifierHostRegistered"}, func(*dbus.Message) { t.poke() })
	if err != nil {
		return err
	}
	defer stop()
	delay := hostRetry
	for {
		seen := t.watchers.Load()
		// Each try has a limit of its own, so that a watcher that never
		// answers does not hide one that takes its place.
		try, cancel := context.WithTimeout(ctx, defaultSetupTimeout)
		present, ready := t.lookForHost(try)
		if ready {
			err := t.register(try)
			if err != nil && try.Err() != nil && ctx.Err() == nil {
				err = errNoAnswer
			}
			switch {
			case err == nil:
				t.waiting.Store(false)
				// A watcher that came meanwhile was left to us.
				if t.watchers.Load() == seen {
					cancel()
					return nil
				}
				t.waiting.Store(true)
				cancel()
				continue
			case err != errNoAnswer && !notYet(err):
				cancel()
				return err
			}
		}
		cancel()
		// Without a watcher there is nothing to ask until one appears.
		var retry <-chan time.Time
		if present {
			retry = time.After(delay)
			delay = min(2*delay, hostRetryMax)
		}
		select {
		case <-t.wake:
			delay = hostRetry
		case <-retry:
		case <-ctx.Done():
		case <-t.bus.Done():
			return ErrUnavailable
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

// lookForHost reports whether a watcher is there, and whether to try
// registering with it: it does not say that it has no host. A watcher
// that cannot tell is tried.
func (t *Tray) lookForHost(ctx context.Context) (present, ready bool) {
	v, err := t.bus.GetProperty(ctx, watcherName, watcherPath, watcherIface, "IsStatusNotifierHostRegistered")
	var ce *dbus.CallError
	if errors.As(err, &ce) && (ce.Name == dbus.ErrNameServiceUnknown || ce.Name == dbus.ErrNameNameHasNoOwner) {
		return false, false
	}
	return true, v != false
}

// errNoAnswer marks a registration that a watcher did not answer in time.
var errNoAnswer = errors.New("tray: the watcher did not answer")

// notYet reports whether a registration failed because the watcher is
// not ready or went away.
func notYet(err error) bool {
	var ce *dbus.CallError
	return dbus.NoService(err) || errors.As(err, &ce) && ce.Name == errNameNoReply
}

// poke tells waitRegister to look again.
func (t *Tray) poke() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// Close removes the item from the tray.
func (t *Tray) Close() error {
	t.mu.Lock()
	t.closed = true
	t.stopMenuWait()
	t.mu.Unlock()
	if t.stopObs != nil {
		t.stopObs()
	}
	return t.bus.Close()
}

// Poll does nothing on Linux, where callbacks run on their own
// goroutine. See the package doc.
func (t *Tray) Poll() {}

// pixmapOf converts an image to the a(iiay) icon format: ARGB32 in
// network byte order.
func pixmapOf(img image.Image) []any {
	if img == nil {
		return []any{}
	}
	b := img.Bounds()
	data := make([]byte, 0, 4*b.Dx()*b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			// Un-premultiply.
			if a != 0 && a != 0xffff {
				r, g, bl = r*0xffff/a, g*0xffff/a, bl*0xffff/a
			}
			data = append(data, byte(a>>8), byte(r>>8), byte(g>>8), byte(bl>>8))
		}
	}
	return []any{[]any{int32(b.Dx()), int32(b.Dy()), data}}
}

func (t *Tray) status() string {
	if t.o.Status == "" {
		return string(Active)
	}
	return string(t.o.Status)
}

func (t *Tray) itemInterface() *dbus.Interface {
	get := func(f func() any) func() any {
		return func() any {
			t.mu.Lock()
			defer t.mu.Unlock()
			return f()
		}
	}
	str := func(f func() string) dbus.Prop { return dbus.Prop{Sig: "s", Get: get(func() any { return f() })} }
	call := func(f func()) {
		if f != nil {
			f()
		}
	}
	return &dbus.Interface{
		Props: map[string]dbus.Prop{
			"Category":            str(func() string { return "ApplicationStatus" }),
			"Id":                  str(func() string { return t.o.ID }),
			"Title":               str(func() string { return t.o.Title }),
			"Status":              str(t.status),
			"WindowId":            {Sig: "i", Get: func() any { return int32(0) }},
			"IconName":            str(t.iconName),
			"IconPixmap":          {Sig: "a(iiay)", Get: get(func() any { return t.pixmap })},
			"OverlayIconName":     str(func() string { return "" }),
			"OverlayIconPixmap":   {Sig: "a(iiay)", Get: func() any { return []any{} }},
			"AttentionIconName":   str(func() string { return t.o.AttentionIcon }),
			"AttentionIconPixmap": {Sig: "a(iiay)", Get: get(func() any { return t.attnPix })},
			"AttentionMovieName":  str(func() string { return "" }),
			"ToolTip": {Sig: "(sa(iiay)ss)", Get: get(func() any {
				return []any{"", []any{}, t.o.Tooltip, ""}
			})},
			"ItemIsMenu":    {Sig: "b", Get: get(func() any { return t.o.OnActivate == nil && len(t.o.Menu) > 0 })},
			"Menu":          {Sig: "o", Get: func() any { return menuPath }},
			"IconThemePath": str(func() string { return "" }),
		},
		Methods: map[string]dbus.Method{
			"ContextMenu": {In: "ii", Call: func(*dbus.Message, []any) ([]any, error) { return nil, nil }},
			"Activate": {In: "ii", Call: func(*dbus.Message, []any) ([]any, error) {
				t.mu.Lock()
				f, menu := t.o.OnActivate, len(t.o.Menu) > 0
				t.mu.Unlock()
				if f == nil && menu {
					// Plasma 5.27 pays no attention to ItemIsMenu and opens
					// the menu only when Activate fails. (6.8 opens it
					// either way.)
					return nil, &dbus.CallError{Name: dbus.ErrNameUnknownMethod, Message: "a click opens the menu"}
				}
				call(f)
				return nil, nil
			}},
			"SecondaryActivate": {In: "ii", Call: func(*dbus.Message, []any) ([]any, error) {
				t.mu.Lock()
				f := t.o.OnSecondaryActivate
				t.mu.Unlock()
				call(f)
				return nil, nil
			}},
			"Scroll": {In: "is", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				t.mu.Lock()
				f := t.o.OnScroll
				t.mu.Unlock()
				if f != nil {
					d, _ := a[0].(int32)
					o, _ := a[1].(string)
					f(int(d), o == "horizontal" || o == "Horizontal")
				}
				return nil, nil
			}},
		},
		Signals: map[string]string{
			"NewTitle": "", "NewIcon": "", "NewAttentionIcon": "", "NewOverlayIcon": "",
			"NewToolTip": "", "NewStatus": "s",
		},
	}
}

func (t *Tray) emit(member string, args ...any) {
	sig := ""
	if len(args) == 1 {
		sig = "s"
	}
	t.bus.Emit(itemPath, itemIface, member, sig, args...)
}

// SetTitle changes the item's title.
func (t *Tray) SetTitle(title string) {
	t.mu.Lock()
	t.o.Title = title
	t.mu.Unlock()
	t.emit("NewTitle")
}

// SetIcon changes the icon to a theme icon, dropping any Image.
func (t *Tray) SetIcon(name string) {
	t.mu.Lock()
	t.o.Icon, t.o.Image, t.pixmap, t.imageSet = name, nil, []any{}, false
	t.mu.Unlock()
	t.emit("NewIcon")
}

// iconName is the item's IconName. Called with t.mu held.
func (t *Tray) iconName() string {
	if t.imageSet {
		return "" // panels take a name before a picture
	}
	return t.o.Icon
}

// SetImage changes the icon to a picture, in place of Options.Icon; nil goes
// back to that. Template marks a monochrome image that macOS should tint for
// the menu bar.
func (t *Tray) SetImage(img image.Image, template bool) {
	t.mu.Lock()
	t.o.Image, t.o.Template, t.pixmap, t.imageSet = img, template, pixmapOf(img), img != nil
	t.mu.Unlock()
	t.emit("NewIcon")
}

// SetAttention changes the icon shown in the NeedsAttention state: a
// theme name, or an image if img is not nil.
//
// Experimental: not seen on a real desktop, and there is no way to say
// whether the picture is a macOS template.
func (t *Tray) SetAttention(name string, img image.Image) {
	t.mu.Lock()
	t.o.AttentionIcon, t.o.AttentionImage, t.attnPix = name, img, pixmapOf(img)
	t.mu.Unlock()
	t.emit("NewAttentionIcon")
}

// SetTooltip changes the tooltip text.
func (t *Tray) SetTooltip(text string) {
	t.mu.Lock()
	t.o.Tooltip = text
	t.mu.Unlock()
	t.emit("NewToolTip")
}

// SetStatus changes how prominently the item shows.
//
// Experimental: not seen on a real desktop, and Passive hides the icon
// altogether on Windows and macOS.
func (t *Tray) SetStatus(s Status) {
	t.mu.Lock()
	t.o.Status = s
	st := t.status()
	t.mu.Unlock()
	t.emit("NewStatus", st)
}

// SetMenu replaces the menu. An open menu of the same shape changes in
// place; one of another shape shows once the open menu has closed (see
// "An open menu" in the package doc).
func (t *Tray) SetMenu(items []*MenuItem) {
	t.setMu.Lock()
	defer t.setMu.Unlock()
	t.mu.Lock()
	t.o.Menu = items
	tree := t.newTree(items)
	t.pending = nil
	switch {
	case t.menuState != menuClosed && sameNodes(t.root, tree.root):
		icons, updated := t.updateTree(tree)
		t.mu.Unlock()
		// Icons go first, on their own: Plasma clears an item's icon when
		// either of icon-name and icon-data goes, also after setting the other.
		if len(icons) > 0 {
			t.bus.Emit(menuPath, menuIface, "ItemsPropertiesUpdated", "a(ia{sv})a(ias)", []any{}, icons)
		}
		if len(updated) > 0 {
			t.bus.Emit(menuPath, menuIface, "ItemsPropertiesUpdated", "a(ia{sv})a(ias)", updated, []any{})
		}
	case t.menuState == menuShown:
		// Plasma deletes the items of an open menu when others take their
		// place, and can crash if a submenu is open.
		t.pending = tree
		t.mu.Unlock()
	default:
		t.showTree(tree)
		rev, asked := t.revision, t.menuState == menuAsked
		t.mu.Unlock()
		if !asked { // else AboutToShow's answer says it
			t.bus.Emit(menuPath, menuIface, "LayoutUpdated", "ui", rev, int32(0))
		}
	}
}

// showPending shows the menu that waited for the open one to close.
func (t *Tray) showPending() {
	t.setMu.Lock()
	defer t.setMu.Unlock()
	t.mu.Lock()
	tree := t.pending
	if tree == nil || t.closed || t.menuState != menuClosed {
		t.mu.Unlock()
		return
	}
	t.pending = nil
	t.showTree(tree)
	rev := t.revision
	t.mu.Unlock()
	t.bus.Emit(menuPath, menuIface, "LayoutUpdated", "ui", rev, int32(0))
}

// CloseMenu does nothing on Linux and the BSDs: a program cannot ask a
// panel to close a menu.
//
// Experimental: new in 0.6.
func (*Tray) CloseMenu() {}

// aboutToShow handles the host's AboutToShow for the root menu and
// reports whether the host must get the layout again.
//
// After a true answer Plasma gets the layout and pays no attention to the
// next LayoutUpdated, which it takes for part of the same change. So none
// is sent before the answer, and one as the host gets the layout (echo):
// else it would miss the next real change. Plasma does the same after any
// answer if its menu is empty.
func (t *Tray) aboutToShow() bool {
	t.menuEvent("AboutToShow")
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending != nil {
		// The menu opens anew: its "closed" never came.
		t.showTree(t.pending)
		t.pending = nil
	}
	stale := t.fetched != t.revision
	t.echo = stale || len(t.root.children) == 0
	return stale
}

// menuEvent takes what the host says about the root menu: "AboutToShow",
// or the events "opened" and "closed". It runs OnMenu when that opens or
// closes the menu.
//
// KDE Plasma calls AboutToShow as the menu opens and sends "opened" right
// after. GNOME's AppIndicator extension sends "opened" first, and also
// calls AboutToShow once as it loads the menu, with nothing opened: so an
// AboutToShow that no "opened" follows counts as closed after openWait.
func (t *Tray) menuEvent(what string) {
	t.menuMu.Lock()
	defer t.menuMu.Unlock()
	if what != "AboutToShow" {
		t.mu.Lock()
		t.stopMenuWait()
		t.mu.Unlock()
	}
	if !t.setMenuOpen(what) || what != "AboutToShow" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed {
		// The wait starts once OnMenu has returned: an "opened" that is
		// already on its way is read after this call's answer.
		t.menuWaits++
		n := t.menuWaits
		t.menuWait = time.AfterFunc(openWait, func() { t.menuNotOpened(n) })
	}
}

// menuNotOpened ends an opening that no "opened" followed, when wait n
// is over.
func (t *Tray) menuNotOpened(n uint64) {
	t.menuMu.Lock()
	defer t.menuMu.Unlock()
	t.mu.Lock()
	// Else "opened" or "closed" came, or Close.
	current := t.menuWait != nil && t.menuWaits == n
	if current {
		t.menuWait = nil
	}
	t.mu.Unlock()
	if current {
		t.setMenuOpen("closed")
	}
}

// setMenuOpen runs OnMenu if what (see menuEvent) is news and the Tray is
// not closed, and reports whether it was. menuMu is held, mu is not.
func (t *Tray) setMenuOpen(what string) bool {
	open := what != "closed"
	t.mu.Lock()
	if t.closed || t.menuOpen == open {
		t.mu.Unlock()
		return false
	}
	t.menuOpen = open
	switch what {
	case "AboutToShow":
		t.menuState = menuAsked
	case "opened":
		t.menuState = menuOpening
	default:
		t.menuState = menuClosed
	}
	t.mu.Unlock()
	if t.o.OnMenu != nil {
		t.o.OnMenu(open)
	}
	if !open {
		t.showPending()
		return true
	}
	t.mu.Lock()
	t.menuState = menuShown
	t.mu.Unlock()
	return true
}

// stopMenuWait ends the wait for "opened"; mu is held.
func (t *Tray) stopMenuWait() {
	if t.menuWait != nil {
		t.menuWait.Stop()
		t.menuWait = nil
	}
}

// showTree makes tree the menu that hosts get; t.mu is held (or t is new).
func (t *Tray) showTree(tree *menuTree) {
	t.revision++
	delete(t.nodes, 0) // the root
	for _, n := range t.nodes {
		// A click needs no picture.
		n.png, n.item.Image = nil, nil
	}
	t.old.add(t.nodes)
	t.root, t.nodes = tree.root, tree.nodes
}

// newTree copies items into nodes; t.mu is held (or t is new). Ids go on
// counting from the previous menu's: a host that still shows the old
// layout, or whose click was already on the bus, sends an old id, and
// that must name the item the user saw, never another one.
func (t *Tray) newTree(items []*MenuItem) *menuTree {
	tree := &menuTree{root: &node{}, nodes: map[int32]*node{}}
	tree.nodes[0] = tree.root
	var build func(parent *node, items []*MenuItem)
	build = func(parent *node, items []*MenuItem) {
		for _, it := range items {
			if it == nil {
				continue
			}
			if t.nextID == math.MaxInt32 {
				t.nextID = 0 // after 2^31 items; 0 is the root
			}
			t.nextID++
			n := &node{id: t.nextID, item: *it, parent: parent}
			n.item.Submenu = nil
			if it.Image != nil && !it.Separator {
				var buf bytes.Buffer
				if png.Encode(&buf, it.Image) == nil {
					n.png = buf.Bytes()
				}
			}
			tree.nodes[n.id] = n
			parent.children = append(parent.children, n)
			build(n, it.Submenu)
		}
	}
	build(tree.root, items)
	return tree
}

// sameNodes reports whether the items below b can take the place of those
// below a by a change of properties alone. Plasma reads an item's type
// and kind of mark only once, and Hidden adds or removes a row.
func sameNodes(a, b *node) bool {
	return slices.EqualFunc(a.children, b.children, func(a, b *node) bool {
		return a.item.Separator == b.item.Separator && a.item.Hidden == b.item.Hidden &&
			a.item.Check == b.item.Check && sameNodes(a, b)
	})
}

// updateTree gives the menu's nodes the items of tree, which has the same
// shape, and keeps their ids. It returns the two lists for
// ItemsPropertiesUpdated: the icons that are gone and the properties that
// changed. t.mu is held.
func (t *Tray) updateTree(tree *menuTree) (gone, updated []any) {
	var walk func(old, now *node)
	walk = func(old, now *node) {
		for i, n := range old.children {
			was := n.props(nil)
			n.item, n.png = now.children[i].item, now.children[i].png
			is := n.props(nil)
			var names []string
			for _, k := range []string{"icon-data", "icon-name"} {
				if was[k] != nil && is[k] == nil {
					names = append(names, k)
				}
			}
			if names != nil {
				gone = append(gone, []any{n.id, names})
			}
			changed := map[string]any{}
			for k, v := range is {
				if !reflect.DeepEqual(v, was[k]) || names != nil && (k == "icon-data" || k == "icon-name") {
					changed[k] = v
				}
			}
			if was["enabled"] != nil && is["enabled"] == nil {
				changed["enabled"] = true
			}
			if len(changed) > 0 {
				updated = append(updated, []any{n.id, changed})
			}
			walk(n, now.children[i])
		}
	}
	walk(t.root, tree.root)
	return gone, updated
}

// props returns a node's dbusmenu properties; t.mu is held.
func (n *node) props(names []string) map[string]any {
	all := map[string]any{}
	it := &n.item
	if n.id == 0 {
		all["children-display"] = "submenu"
	} else if it.Separator {
		all["type"] = "separator"
		if it.Hidden {
			all["visible"] = false
		}
	} else {
		all["label"] = it.Label
		if it.Disabled {
			all["enabled"] = false
		}
		if it.Hidden {
			all["visible"] = false
		}
		if it.Icon != "" {
			all["icon-name"] = it.Icon
		}
		if n.png != nil {
			all["icon-data"] = n.png
		}
		switch it.Check {
		case Checkbox:
			all["toggle-type"] = "checkmark"
		case Radio:
			all["toggle-type"] = "radio"
		}
		if it.Check != NoCheck {
			state := int32(0)
			if it.Checked {
				state = 1
			}
			all["toggle-state"] = state
		}
		if len(n.children) > 0 {
			all["children-display"] = "submenu"
		}
	}
	if len(names) == 0 {
		return all
	}
	out := map[string]any{}
	for _, k := range names {
		if v, ok := all[k]; ok {
			out[k] = v
		}
	}
	return out
}

// layout returns the (ia{sv}av) layout of n to depth (-1: all).
func (n *node) layout(depth int32, names []string) []any {
	children := []any{}
	if depth != 0 {
		for _, c := range n.children {
			children = append(children, dbus.Variant{Sig: "(ia{sv}av)", Value: c.layout(depth-1, names)})
		}
	}
	return []any{n.id, n.props(names), children}
}

func (t *Tray) menuInterface() *dbus.Interface {
	unknown := func(id int32) error {
		return &dbus.CallError{Name: dbus.ErrNameInvalidArgs, Message: fmt.Sprintf("no menu item %d", id)}
	}
	return &dbus.Interface{
		Props: map[string]dbus.Prop{
			"Version":       {Sig: "u", Get: func() any { return uint32(3) }},
			"TextDirection": {Sig: "s", Get: func() any { return "ltr" }},
			"Status":        {Sig: "s", Get: func() any { return "normal" }},
			"IconThemePath": {Sig: "as", Get: func() any { return []string{} }},
		},
		Methods: map[string]dbus.Method{
			"GetLayout": {In: "iias", Out: "u(ia{sv}av)", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				id, depth, names := a[0].(int32), a[1].(int32), a[2].([]string)
				t.mu.Lock()
				defer t.mu.Unlock()
				n := t.nodes[id]
				if n == nil {
					return nil, unknown(id)
				}
				if id == 0 {
					t.fetched = t.revision
					if t.echo {
						t.echo = false
						t.bus.Emit(menuPath, menuIface, "LayoutUpdated", "ui", t.revision, int32(0))
					}
				}
				return []any{t.revision, n.layout(depth, names)}, nil
			}},
			"GetGroupProperties": {In: "aias", Out: "a(ia{sv})", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				ids, names := a[0].([]any), a[1].([]string)
				t.mu.Lock()
				defer t.mu.Unlock()
				out := []any{}
				add := func(n *node) { out = append(out, []any{n.id, n.props(names)}) }
				if len(ids) == 0 {
					var walk func(n *node)
					walk = func(n *node) {
						add(n)
						for _, c := range n.children {
							walk(c)
						}
					}
					walk(t.root)
				}
				// Each item once: a caller repeating an ID would otherwise
				// get its properties (icon included) once per repeat.
				seen := map[int32]bool{}
				for _, v := range ids {
					id := v.(int32)
					if n := t.nodes[id]; n != nil && !seen[id] {
						seen[id] = true
						add(n)
					}
				}
				return []any{out}, nil
			}},
			"GetProperty": {In: "is", Out: "v", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				id, name := a[0].(int32), a[1].(string)
				t.mu.Lock()
				defer t.mu.Unlock()
				n := t.nodes[id]
				if n == nil {
					return nil, unknown(id)
				}
				v, ok := n.props(nil)[name]
				if !ok {
					return nil, &dbus.CallError{Name: dbus.ErrNameInvalidArgs, Message: "no property " + name}
				}
				return []any{v}, nil
			}},
			"Event": {In: "isvu", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				id, ev := a[0].(int32), a[1].(string)
				if ev == "clicked" {
					return nil, t.click(id)
				}
				// Other ids are submenus, which OnMenu does not tell of.
				if id == 0 && (ev == "opened" || ev == "closed") {
					t.menuEvent(ev)
				}
				return nil, nil
			}},
			"EventGroup": {In: "a(isvu)", Out: "ai", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				bad := []any{}
				for _, e := range a[0].([]any) {
					f := e.([]any)
					id, ev := f[0].(int32), f[1].(string)
					switch {
					case ev == "clicked":
						if t.click(id) != nil {
							bad = append(bad, id)
						}
					case id == 0 && (ev == "opened" || ev == "closed"):
						t.menuEvent(ev)
					}
				}
				return []any{bad}, nil
			}},
			"AboutToShow": {In: "i", Out: "b", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				return []any{a[0].(int32) == 0 && t.aboutToShow()}, nil
			}},
			"AboutToShowGroup": {In: "ai", Out: "aiai", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				updated := []any{}
				if slices.Contains(a[0].([]any), any(int32(0))) && t.aboutToShow() {
					updated = append(updated, int32(0))
				}
				return []any{updated, []any{}}, nil
			}},
		},
		Signals: map[string]string{
			"ItemsPropertiesUpdated":  "a(ia{sv})a(ias)",
			"LayoutUpdated":           "ui",
			"ItemActivationRequested": "iu",
		},
	}
}

// click handles a click on menu item id: flips checks, tells the host
// what changed, and runs the callbacks.
func (t *Tray) click(id int32) error {
	t.mu.Lock()
	n := t.nodes[id]
	current := n != nil
	if !current {
		n, _ = t.old.find(id)
	}
	if n == nil || id == 0 {
		t.mu.Unlock()
		return &dbus.CallError{Name: dbus.ErrNameInvalidArgs, Message: fmt.Sprintf("no menu item %d", id)}
	}
	if n.item.Disabled || n.item.Separator {
		t.mu.Unlock()
		return nil
	}
	type toggled struct {
		f  func(bool)
		on bool
	}
	var toggles []toggled
	var changed []*node
	switch n.item.Check {
	case Checkbox:
		n.item.Checked = !n.item.Checked
		changed = append(changed, n)
		toggles = append(toggles, toggled{n.item.OnToggle, n.item.Checked})
	case Radio:
		if !n.item.Checked {
			// Clear the other items of this run of adjacent radio items.
			sibs := n.parent.children
			i := 0
			for sibs[i] != n {
				i++
			}
			lo, hi := i, i
			for lo > 0 && sibs[lo-1].item.Check == Radio {
				lo--
			}
			for hi+1 < len(sibs) && sibs[hi+1].item.Check == Radio {
				hi++
			}
			for _, s := range sibs[lo : hi+1] {
				if s.item.Checked {
					s.item.Checked = false
					changed = append(changed, s)
					toggles = append(toggles, toggled{s.item.OnToggle, false})
				}
			}
			n.item.Checked = true
			changed = append(changed, n)
			toggles = append(toggles, toggled{n.item.OnToggle, true})
		}
	}
	var updated []any
	for _, c := range changed {
		updated = append(updated, []any{c.id, c.props([]string{"toggle-state"})})
	}
	click := n.item.OnClick
	t.mu.Unlock()
	if current && len(updated) > 0 {
		t.bus.Emit(menuPath, menuIface, "ItemsPropertiesUpdated", "a(ia{sv})a(ias)", updated, []any{})
	}
	for _, tg := range toggles {
		if tg.f != nil {
			tg.f(tg.on)
		}
	}
	if click != nil {
		click()
	}
	return nil
}
