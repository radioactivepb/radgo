//go:build darwin

package tray

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"sync"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// Tray is a status item in the macOS menu bar. New, the setters and Poll
// must run on the main thread, inside a running NSApplication.
type Tray struct {
	mu      sync.Mutex
	o       Options
	item    objc.ID // NSStatusItem
	sink    *objc.Collector
	items   map[int]*MenuItem // menu item tag -> item (the tray's copies)
	parents map[int][]*MenuItem
	// nextTag is the last tag given out. It keeps counting across
	// SetMenu, so a tag never names two items (#376, as #339 for SNI).
	nextTag int
	// old has the items of earlier menus, for a click that was still
	// queued when SetMenu ran.
	old replaced[int, chosen]
}

// chosen is an item of a menu and the items beside it.
type chosen struct {
	item     *MenuItem
	siblings []*MenuItem
}

// newMaps starts the maps of a new menu and keeps the last one's items.
func (t *Tray) newMaps() {
	last := make(map[int]chosen, len(t.items))
	for tag, it := range t.items {
		it.Image = nil // a click needs no picture
		last[tag] = chosen{it, t.parents[tag]}
	}
	t.old.add(last)
	t.items = map[int]*MenuItem{}
	t.parents = map[int][]*MenuItem{}
}

// New adds a status item to the menu bar. A nil o means all defaults.
// New keeps a copy of *o; changing it afterwards has no effect. ctx is
// accepted for symmetry with the other platforms; creating the item
// does no waiting I/O.
func New(_ context.Context, o *Options) (*Tray, error) {
	if o == nil {
		o = &Options{}
	}
	if err := objc.Framework("AppKit"); err != nil {
		return nil, ErrUnavailable
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	bar := objc.Class("NSStatusBar").Send("systemStatusBar")
	if bar == 0 {
		return nil, ErrUnavailable
	}
	t := &Tray{o: *o, sink: objc.NewCollector()}
	t.item = bar.Send("statusItemWithLength:", float64(-1)).Retain() // NSVariableStatusItemLength
	if t.item == 0 {
		return nil, errors.New("tray: could not create the status item")
	}
	t.refreshIcon()
	t.SetTooltip(o.Tooltip)
	t.SetMenu(o.Menu)
	return t, nil
}

func (t *Tray) button() objc.ID { return t.item.Send("button") }

func (t *Tray) refreshIcon() {
	b := t.button()
	img := t.o.Image
	if t.o.Status == NeedsAttention && t.o.AttentionImage != nil {
		img = t.o.AttentionImage
	}
	if ns := nsImage(img, 18); ns != 0 {
		ns.Send("setTemplate:", t.o.Template)
		b.Send("setImage:", ns)
		b.Send("setTitle:", objc.String(""))
	} else {
		b.Send("setImage:", objc.ID(0))
		title := t.o.Title
		if title == "" {
			title = t.o.ID
		}
		b.Send("setTitle:", objc.String(title))
	}
}

// nsImage converts img to an autoreleased NSImage sized to points tall.
func nsImage(img image.Image, points float64) objc.ID {
	if img == nil {
		return 0
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return 0
	}
	ns := objc.Class("NSImage").Send("alloc").Send("initWithData:", objc.Data(buf.Bytes()))
	if ns == 0 {
		return 0
	}
	b := img.Bounds()
	w := points
	if b.Dy() > 0 {
		w = points * float64(b.Dx()) / float64(b.Dy())
	}
	ns.Send("setSize:", objc.Size{W: w, H: points})
	return ns.Send("autorelease")
}

// Close removes the status item.
func (t *Tray) Close() error {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	objc.Class("NSStatusBar").Send("systemStatusBar").Send("removeStatusItem:", t.item)
	t.item.Release()
	t.sink.Free()
	return nil
}

// SetTitle changes the title, shown when there is no image.
func (t *Tray) SetTitle(title string) {
	t.o.Title = title
	t.refreshIcon()
}

// SetIcon does nothing visible on macOS, which has no icon themes,
// except dropping the image so the title shows.
func (t *Tray) SetIcon(name string) {
	t.o.Icon, t.o.Image = name, nil
	t.refreshIcon()
}

// SetImage changes the icon. Template marks a monochrome image that
// macOS tints for the menu bar.
func (t *Tray) SetImage(img image.Image, template bool) {
	t.o.Image, t.o.Template = img, template
	t.refreshIcon()
}

// SetAttention changes the image shown in the NeedsAttention state.
func (t *Tray) SetAttention(name string, img image.Image) {
	t.o.AttentionIcon, t.o.AttentionImage = name, img
	t.refreshIcon()
}

// SetTooltip changes the tooltip text.
func (t *Tray) SetTooltip(text string) {
	t.o.Tooltip = text
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	t.button().Send("setToolTip:", objc.String(text))
}

// SetStatus changes the item's state: Passive hides it, NeedsAttention
// shows the attention image.
func (t *Tray) SetStatus(s Status) {
	t.o.Status = s
	t.item.Send("setVisible:", s != Passive)
	t.refreshIcon()
}

// SetMenu replaces the menu.
func (t *Tray) SetMenu(items []*MenuItem) {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	t.o.Menu = items
	t.newMaps()
	if len(items) == 0 {
		t.item.Send("setMenu:", objc.ID(0))
		b := t.button()
		b.Send("setTarget:", t.sink.ID())
		b.Send("setAction:", t.sink.Sel())
		return
	}
	t.item.Send("setMenu:", t.buildMenu(items, &t.nextTag))
}

func (t *Tray) buildMenu(items []*MenuItem, next *int) objc.ID {
	menu := objc.Class("NSMenu").Send("alloc").Send("init").Send("autorelease")
	menu.Send("setAutoenablesItems:", false)
	var copies []*MenuItem
	for _, it := range items {
		if it == nil {
			continue
		}
		c := *it
		copies = append(copies, &c)
	}
	for _, c := range copies {
		if c.Separator {
			if !c.Hidden {
				menu.Send("addItem:", objc.Class("NSMenuItem").Send("separatorItem"))
			}
			continue
		}
		*next++
		tag := *next
		t.items[tag] = c
		t.parents[tag] = copies
		label := plainLabel(c.Label)
		mi := objc.Class("NSMenuItem").Send("alloc").Send("initWithTitle:action:keyEquivalent:",
			objc.String(label), t.sink.Sel(), objc.String("")).Send("autorelease")
		mi.Send("setTarget:", t.sink.ID())
		mi.Send("setTag:", tag)
		mi.Send("setEnabled:", !c.Disabled)
		mi.Send("setHidden:", c.Hidden)
		if c.Check != NoCheck && c.Checked {
			mi.Send("setState:", 1)
		}
		if ns := nsImage(c.Image, 16); ns != 0 {
			mi.Send("setImage:", ns)
		}
		if len(c.Submenu) > 0 {
			mi.Send("setSubmenu:", t.buildMenu(c.Submenu, next))
		}
		menu.Send("addItem:", mi)
	}
	return menu
}

// Poll runs the callbacks for clicks since the last call. Call it from
// the main thread's event loop, regularly: nothing else calls it, and
// until it runs, clicks wait in a queue (see the package doc).
func (t *Tray) Poll() {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	for _, sender := range t.sink.Drain() {
		isItem := sender.SendBool("isKindOfClass:", objc.Class("NSMenuItem"))
		tag := int(sender.SendUint("tag"))
		sender.Release()
		if !isItem {
			if t.o.OnActivate != nil {
				t.o.OnActivate()
			}
			continue
		}
		t.click(tag)
	}
}

func (t *Tray) click(tag int) {
	it, sibs := t.items[tag], t.parents[tag]
	if it == nil {
		c, _ := t.old.find(tag)
		it, sibs = c.item, c.siblings
	}
	if it == nil {
		return
	}
	type toggled struct {
		f  func(bool)
		on bool
	}
	var toggles []toggled
	switch it.Check {
	case Checkbox:
		it.Checked = !it.Checked
		toggles = append(toggles, toggled{it.OnToggle, it.Checked})
	case Radio:
		if !it.Checked {
			i := 0
			for sibs[i] != it {
				i++
			}
			lo, hi := i, i
			for lo > 0 && sibs[lo-1].Check == Radio {
				lo--
			}
			for hi+1 < len(sibs) && sibs[hi+1].Check == Radio {
				hi++
			}
			for _, s := range sibs[lo : hi+1] {
				if s.Checked {
					s.Checked = false
					toggles = append(toggles, toggled{s.OnToggle, false})
				}
			}
			it.Checked = true
			toggles = append(toggles, toggled{it.OnToggle, true})
		}
	}
	if len(toggles) > 0 {
		t.syncChecks(t.item.Send("menu"))
	}
	for _, tg := range toggles {
		if tg.f != nil {
			tg.f(tg.on)
		}
	}
	if it.OnClick != nil {
		it.OnClick()
	}
}

// syncChecks updates the menu's check marks from the tray's copies.
func (t *Tray) syncChecks(menu objc.ID) {
	for _, mi := range menu.Send("itemArray").Items() {
		if it := t.items[int(mi.SendUint("tag"))]; it != nil && it.Check != NoCheck {
			state := 0
			if it.Checked {
				state = 1
			}
			mi.Send("setState:", state)
		}
		if sub := mi.Send("submenu"); sub != 0 {
			t.syncChecks(sub)
		}
	}
}
