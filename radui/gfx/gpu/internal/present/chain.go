//go:build linux && (amd64 || arm64)

package present

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/stale"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Card is the part of [vulkan.Device] that a [Chain] needs.
type Card interface {
	Card() (primary, render uint64)
	Modifiers(f device.Format) ([]uint64, error)
	NewShared(f device.Format, w, h int, modifiers []uint64) (*vulkan.Shared, error)
	SyncFile(t device.Ticket) (int, error)
	// ImplicitSync reports whether the driver puts its fences into
	// dma-bufs and waits for those of others.
	ImplicitSync() bool
}

// ErrUnsupported means that this compositor and this card can't share
// pictures. The CPU renderer is for such systems.
var ErrUnsupported = fmt.Errorf("%w: the compositor can't show pictures of this graphics card", render.ErrUnsupported)

// Display is what a compositor offers for showing a card's pictures.
type Display struct {
	conn   *wayland.Conn
	dmabuf *wayland.DmabufManager
	sync   *wayland.SyncobjManager // nil without explicit synchronization
	colors colorManager
}

// NewDisplay binds what it needs from the registry. Its methods and those
// of its chains belong on the goroutine that dispatches the connection.
func NewDisplay(reg *wayland.Registry) (*Display, error) {
	d := &Display{conn: reg.Conn(), dmabuf: &wayland.DmabufManager{}}
	g, ok := reg.Find("zwp_linux_dmabuf_v1")
	if !ok || g.Version < 4 {
		return nil, fmt.Errorf("%w: no zwp_linux_dmabuf_v1 of version 4", ErrUnsupported)
	}
	if err := reg.Bind(g, 4, &d.dmabuf.Proxy, d.dmabuf); err != nil {
		return nil, err
	}
	if g, ok := reg.Find("wp_linux_drm_syncobj_manager_v1"); ok {
		d.sync = &wayland.SyncobjManager{}
		if err := reg.Bind(g, 1, &d.sync.Proxy, d.sync); err != nil {
			return nil, err
		}
	}
	if err := d.colors.bind(reg); err != nil {
		return nil, err
	}
	return d, nil
}

// Close gives back what NewDisplay bound. The chains must be closed.
func (d *Display) Close() {
	d.dmabuf.Destroy()
	if d.sync != nil {
		d.sync.Destroy()
	}
	d.colors.close()
}

// Card returns the device number of the card that the compositor draws
// with. The app should draw with the same one.
func (d *Display) Card() (uint64, error) {
	f, err := d.dmabuf.GetDefaultFeedback()
	if err != nil {
		return 0, err
	}
	var number uint64
	f.OnMainDevice = func(dev []byte) { number = deviceNumber(dev) }
	if err := d.conn.Roundtrip(); err != nil {
		return 0, err
	}
	return number, f.Destroy()
}

func deviceNumber(b []byte) uint64 {
	if len(b) != 8 {
		return 0
	}
	return binary.LittleEndian.Uint64(b)
}

const (
	fourccXR24 = 'X' | 'R'<<8 | '2'<<16 | '4'<<24 // blue, green, red, nothing
	fourccAR24 = 'A' | 'R'<<8 | '2'<<16 | '4'<<24 // blue, green, red, alpha; premultiplied

	fourccXB4H = 'X' | 'B'<<8 | '4'<<16 | 'H'<<24 // floats of 16 bits: red, green, blue, nothing
	fourccAB4H = 'A' | 'B'<<8 | '4'<<16 | 'H'<<24 // and with alpha; premultiplied

	maxPictures = 4
	// A picture that isn't used for so many frames is given back.
	idleFrames = 100
)

// Chain is the pictures of one surface. For each frame the caller takes a
// picture with Next, lets Copy bring it up to date, submits the frame,
// calls Attach and commits the surface.
type Chain struct {
	d        *Display
	card     Card
	surface  *wayland.Surface
	node     int // of the card, -1 without explicit synchronization
	sync     *wayland.SyncobjSurface
	feedback *wayland.DmabufFeedback
	// These functions are others in tests.
	newTimeline func() (timeline, error)
	canAttach   func(dmaBuf int) error
	waitAny     func(ls []timeline, points []uint64, timeout time.Duration) (bool, error)

	table []byte // the compositor's formats
	ours  bool   // the tranche that is coming is for our card
	told  int    // how many whole feedbacks there were; each ends what was taken
	usual kind   // of pictures
	wide  kind   // those for HDR: see SetWide
	kind  *kind  // what Next returns
	color colors

	pictures []*Picture
	making   *Picture // the compositor hasn't answered yet
	last     *Picture // of the card before Renew, on the screen until the next frame
	err      error
	frames   uint64

	// A goroutine waits for the first picture to become free. A point on
	// the timeline stop, or a write to stopFD, ends it.
	stop    timeline
	stops   uint64
	stopFD  int
	waiting chan struct{} // nil without one, closed when it has ended
	enough  atomic.Bool
}

// kind is one of the two kinds of pictures that a chain can have.
type kind struct {
	format  device.Format
	fourcc  uint32
	can     []uint64   // modifiers that the card has for it
	next    []uint64   // those of the tranche that is coming
	coming  [][]uint64 // and of the ones before it
	layouts [][]uint64 // those of the last whole feedback, best first
	mods    []uint64   // in use
	refused []uint64
	taken   []uint64 // the compositor has made buffers of these
}

func usual(translucent bool) kind {
	if translucent {
		return kind{format: device.BGRA8, fourcc: fourccAR24}
	}
	return kind{format: device.BGRA8, fourcc: fourccXR24}
}

func wide(translucent bool) kind {
	if translucent {
		return kind{format: device.RGBA16F, fourcc: fourccAB4H}
	}
	return kind{format: device.RGBA16F, fourcc: fourccXB4H}
}

// Picture is one of a surface's buffers.
type Picture struct {
	Texture *vulkan.Shared
	Size    image.Point

	chain    *Chain
	kind     *kind
	buffer   *wayland.Buffer
	params   *wayland.DmabufParams
	asked    bool       // the compositor will answer to params
	stale    stale.Area // where it differs from the last frame
	shown    uint64     // number of the last frame it showed, 0 without one
	made     uint64     // number of the last frame when it was made
	since    int        // chain.told when it was made
	line     timeline
	remote   *wayland.SyncobjTimeline
	point    uint64 // the last one asked for: the compositor's release
	attached bool   // and not released yet
	told     bool   // Released has returned it
}

// NewChain makes the chain of a surface, which can't have buffers of
// another kind until Close.
func (d *Display) NewChain(card Card, s *wayland.Surface, translucent bool) (*Chain, error) {
	c := &Chain{d: d, card: card, surface: s, usual: usual(translucent), wide: wide(translucent), node: -1, stopFD: -1, canAttach: canAttach}
	if d.sync == nil && !card.ImplicitSync() {
		// Nobody would say when a picture is free again.
		return nil, fmt.Errorf("%w: it has no wp_linux_drm_syncobj_manager_v1, which this driver needs", ErrUnsupported)
	}
	primary, render := card.Card()
	if d.sync != nil {
		var err error
		if c.node, err = openNode(render, primary); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
		}
		c.newTimeline = func() (timeline, error) {
			t, err := newTimeline(c.node)
			if err != nil {
				return nil, err // not a nil *drmTimeline
			}
			return t, nil
		}
		c.waitAny = waitAny
	}
	if err := c.start(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Chain) start() error {
	c.kind = &c.usual
	var err error
	if c.usual.can, err = c.card.Modifiers(c.usual.format); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	if c.d.colors.can() {
		// Without them HDR video looks as it does elsewhere.
		c.wide.can, _ = c.card.Modifiers(c.wide.format)
	}
	if c.d.sync != nil {
		if c.stop, err = c.newTimeline(); err != nil {
			return fmt.Errorf("%w: %w", ErrUnsupported, err)
		}
		if c.sync, err = c.d.sync.GetSurface(c.surface); err != nil {
			return err
		}
	} else if c.stopFD, err = eventFD(); err != nil {
		return err
	}
	if c.feedback, err = c.d.dmabuf.GetSurfaceFeedback(c.surface); err != nil {
		return err
	}
	primary, render := c.card.Card()
	f := c.feedback
	f.OnFormatTable = func(fd int, size uint32) { c.table = readTable(fd, size) }
	f.OnTrancheTargetDevice = func(dev []byte) {
		n := deviceNumber(dev)
		c.ours = n != 0 && (n == primary || n == render)
	}
	f.OnTrancheFormats = func(indices []byte) {
		le := binary.LittleEndian
		for ; len(indices) >= 2; indices = indices[2:] {
			i := 16 * int(le.Uint16(indices))
			if i+16 > len(c.table) {
				continue
			}
			for _, k := range []*kind{&c.usual, &c.wide} {
				if m := le.Uint64(c.table[i+8:]); le.Uint32(c.table[i:]) == k.fourcc && slices.Contains(k.can, m) {
					k.next = append(k.next, m)
				}
			}
		}
	}
	f.OnTrancheDone = func() {
		for _, k := range []*kind{&c.usual, &c.wide} {
			if c.ours && len(k.next) > 0 {
				k.coming = append(k.coming, k.next)
			}
			k.next = nil
		}
		c.ours = false
	}
	f.OnDone = func() {
		c.told++
		for _, k := range []*kind{&c.usual, &c.wide} {
			k.layouts, k.coming, k.next, k.taken = k.coming, nil, nil, nil
			c.choose(k)
		}
	}
	return nil
}

// choose takes the best layouts that weren't refused. Next then frees the
// pictures that have none of these.
func (c *Chain) choose(k *kind) {
	k.mods = nil
	for _, l := range k.layouts {
		k.mods = slices.DeleteFunc(slices.Clone(l), func(m uint64) bool { return slices.Contains(k.refused, m) })
		if len(k.mods) > 0 {
			return
		}
	}
	if k == &c.wide {
		return // Headroom says so
	}
	// Also after the compositor changed to another card: its old answers
	// don't hold any more.
	why := "no layout in common"
	if len(k.layouts) > 0 {
		why = "it refused every layout"
	}
	c.fail(fmt.Errorf("%w: %s", ErrUnsupported, why))
}

func (c *Chain) fail(err error) {
	if c.err == nil {
		c.err = err
	}
}

func readTable(fd int, size uint32) []byte {
	defer syscall.Close(fd)
	var st syscall.Stat_t
	if size == 0 || size > 1<<20 || syscall.Fstat(fd, &st) != nil || st.Size < int64(size) {
		return nil // reading past the end of a file would end the app
	}
	b, err := syscall.Mmap(fd, 0, int(size), syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		return nil
	}
	defer syscall.Munmap(b)
	return slices.Clone(b)
}

// Next returns a picture that the caller may draw on. It is nil without an
// error if there is none yet: dispatch the connection and ask again, for
// the same size, since a picture of another size starts from the beginning.
// That is only so until the compositor has taken a first picture; later ones
// are there at once, however fast the size changes.
// An error means that this chain won't work any more.
func (c *Chain) Next(size image.Point) (*Picture, error) {
	c.stopWaiting()
	if c.last != nil && c.frames > c.last.shown {
		c.last.free()
		c.last = nil
	}
	if c.err != nil {
		return nil, c.err
	}
	var free *Picture
	c.pictures = slices.DeleteFunc(c.pictures, func(p *Picture) bool {
		if p.Size != size || p.kind != c.kind {
			p.free() // the compositor keeps the memory for as long as it reads it
			return true
		}
		done, err := p.released()
		if err != nil {
			c.fail(err)
		}
		if !done {
			return false
		}
		if c.frames-max(p.shown, p.made) > idleFrames || !slices.Contains(c.kind.mods, p.Texture.Modifier) {
			p.free()
			return true
		}
		if free == nil || p.shown > free.shown {
			free = p // the one with the least to copy
		}
		return false
	})
	if c.err != nil {
		return nil, c.err
	}
	if free != nil {
		return free, nil
	}
	if m := c.making; m != nil && (m.Size != size || m.kind != c.kind) {
		m.free()
		c.making = nil
	}
	switch {
	case c.making != nil || len(c.kind.mods) == 0:
	case len(c.pictures) < maxPictures:
		p, err := c.make(size)
		if err != nil {
			c.fail(err)
			return nil, c.err
		}
		return p, nil
	default:
		c.wait()
	}
	return nil, nil
}

// make asks the compositor for a buffer. The picture is nil if its answer
// must be waited for.
func (c *Chain) make(size image.Point) (*Picture, error) {
	k := c.kind
	t, err := c.card.NewShared(k.format, size.X, size.Y, k.mods)
	if err != nil {
		if k == &c.wide { // such as for lack of memory: twice as much as for a usual one
			k.layouts, k.mods = nil, nil
			return nil, nil // Headroom says so
		}
		return nil, err
	}
	p := &Picture{Texture: t, Size: size, chain: c, kind: k, since: c.told, stale: stale.Whole(size)}
	c.making = p
	if c.sync == nil {
		if err := c.canAttach(t.FD); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
		}
	} else {
		if p.line, err = c.newTimeline(); err != nil {
			return nil, err
		}
		fd, err := p.line.FD()
		if err != nil {
			return nil, err
		}
		p.remote, err = c.d.sync.ImportTimeline(fd)
		syscall.Close(fd)
		if err != nil {
			return nil, err
		}
	}
	if p.params, err = c.d.dmabuf.CreateParams(); err != nil {
		return nil, err
	}
	for i, a := range t.Planes {
		if err := p.params.Add(t.FD, uint32(i), a.Offset, a.Stride, t.Modifier); err != nil {
			return nil, err
		}
	}
	created := func(b *wayland.Buffer) {
		p.params.Destroy()
		p.params, p.buffer, p.made = nil, b, c.frames
		b.OnRelease = func() {
			if c.sync == nil {
				p.attached = false
			}
		}
		c.making = nil
		c.pictures = append(c.pictures, p)
	}
	// A round trip for every new size would leave a window without a picture
	// for as long as it is being resized. A compositor that can't take this
	// one after all ends the connection, so windows that have a picture to
	// show wait for its answer.
	if len(c.pictures) == 0 && slices.Contains(k.taken, t.Modifier) {
		b, err := p.params.CreateImmed(int32(size.X), int32(size.Y), k.fourcc)
		if err != nil {
			return nil, err
		}
		created(b)
		return p, nil
	}
	p.params.OnCreated = func(b *wayland.Buffer) {
		p.taken()
		created(b)
	}
	p.params.OnFailed = func() {
		p.asked = false
		c.making = nil
		p.free()
		k.refused = append(k.refused, t.Modifier)
		c.choose(k)
	}
	p.asked = true
	return nil, p.params.Create(int32(size.X), int32(size.Y), k.fourcc)
}

// taken notes that the compositor has made a buffer of p.
func (p *Picture) taken() {
	if c := p.chain; p.since == c.told {
		p.kind.taken = append(p.kind.taken, p.Texture.Modifier)
	}
}

// released reports whether the compositor and its card are done with p.
func (p *Picture) released() (bool, error) {
	if p.chain.sync == nil {
		return !p.attached && ready(0, p.Texture.FD), nil
	}
	if p.attached {
		done, err := p.line.Wait(p.point, 0)
		if err != nil {
			return false, err
		}
		p.attached = !done
	}
	return !p.attached, nil
}

// wait wakes the connection when one of the pictures, which are all in use,
// is free. The compositor sends no event for a point on a timeline, nor for
// a fence in a dma-buf.
func (c *Chain) wait() {
	const turn = time.Second // in case that ending the wait fails
	var wait func() bool
	if c.sync != nil {
		ls, points := []timeline{c.stop}, []uint64{c.stops + 1}
		for _, p := range c.pictures {
			ls, points = append(ls, p.line), append(points, p.point)
		}
		// Next will meet the error too.
		wait = func() bool { done, err := c.waitAny(ls, points, turn); return done || err != nil }
	} else {
		fds := []int{c.stopFD}
		for _, p := range c.pictures {
			if !p.attached { // otherwise wl_buffer.release will wake it
				fds = append(fds, p.Texture.FD)
			}
		}
		if len(fds) == 1 {
			return
		}
		wait = func() bool { return ready(turn, fds...) }
	}
	ended := make(chan struct{})
	c.waiting = ended
	c.enough.Store(false)
	go func() {
		defer close(ended)
		for !c.enough.Load() {
			if wait() {
				if !c.enough.Load() {
					c.d.conn.Wake()
				}
				return
			}
		}
	}()
}

// stopWaiting ends the waiting goroutine, which uses the pictures.
func (c *Chain) stopWaiting() {
	if c.waiting == nil {
		return
	}
	c.enough.Store(true)
	if c.sync != nil {
		c.stops++
		c.stop.Set(c.stops, -1)
		<-c.waiting
	} else {
		var b [8]byte
		b[0] = 1
		syscall.Write(c.stopFD, b[:])
		<-c.waiting
		syscall.Read(c.stopFD, b[:]) // back to zero
	}
	c.waiting = nil
}

// Copy adds the operations to f that make p show the parts, which cover the
// surface, when only damage has changed since the last frame.
func (c *Chain) Copy(f *device.Frame, p *Picture, damage []image.Rectangle, parts ...device.Part) {
	for _, q := range c.pictures {
		for _, r := range damage {
			q.stale.Add(r, q.Size)
		}
	}
	p.stale.Copy(f, p.Texture.Texture, parts)
}

// Attach attaches p to the surface for the next commit, which must follow.
// t is the frame that Copy was called for. The compositor waits for it.
func (c *Chain) Attach(p *Picture, t device.Ticket) error {
	file, err := c.card.SyncFile(t)
	if err != nil {
		return err
	}
	if c.sync == nil {
		if err := attach(p.Texture.FD, file); err != nil {
			return err
		}
	} else {
		acquire, release := p.point+1, p.point+2
		if err := p.line.Set(acquire, file); err != nil {
			return err
		}
		if err := c.sync.SetAcquirePoint(p.remote, acquire); err != nil {
			return err
		}
		if err := c.sync.SetReleasePoint(p.remote, release); err != nil {
			return err
		}
		p.point = release
	}
	if err := c.color.attach(&c.d.colors, c.surface, p.kind == &c.wide); err != nil {
		return err
	}
	c.frames++
	p.shown, p.attached, p.told, p.stale = c.frames, true, false, p.stale[:0]
	return c.surface.Attach(p.buffer, 0, 0)
}

func (p *Picture) free() {
	p.chain.stopWaiting()
	if q := p.params; q != nil && p.asked {
		// The answer may be on its way, with a buffer in it.
		q.OnCreated = func(b *wayland.Buffer) { p.taken(); b.Destroy(); q.Destroy() }
		q.OnFailed = func() { q.Destroy() }
	} else if q != nil {
		q.Destroy()
	}
	if p.buffer != nil {
		p.buffer.Destroy()
	}
	if p.remote != nil {
		p.remote.Destroy()
	}
	if p.line != nil {
		p.line.Close()
	}
	p.params, p.buffer, p.remote, p.line = nil, nil, nil, nil
	p.Texture.Free()
}

// Close frees everything. The surface can have buffers of another kind
// after that.
func (c *Chain) Close() {
	c.stopWaiting()
	if c.making != nil {
		c.pictures = append(c.pictures, c.making)
	}
	for _, p := range c.pictures {
		p.free()
	}
	if c.last != nil {
		c.last.free()
	}
	c.pictures, c.making, c.last = nil, nil, nil
	if c.feedback != nil {
		c.feedback.Destroy()
		c.feedback = nil
	}
	if c.sync != nil {
		c.sync.Destroy()
		c.sync = nil
	}
	c.color.close()
	if c.stop != nil {
		c.stop.Close()
		c.stop = nil
	}
	for _, fd := range []*int{&c.node, &c.stopFD} {
		if *fd >= 0 {
			syscall.Close(*fd)
		}
		*fd = -1
	}
	c.fail(errors.New("present: the chain is closed"))
}

// Renew has the chain go on with another device of the same card and driver.
// The surface keeps showing the last picture, whose memory the compositor
// has too, until there is a next one, which is then drawn as a whole. The old
// device can be closed.
func (c *Chain) Renew(card Card) {
	c.stopWaiting()
	c.card = card
	if c.making != nil {
		c.pictures = append(c.pictures, c.making)
		c.making = nil
	}
	for _, p := range c.pictures {
		if c.frames > 0 && p.shown == c.frames {
			if c.last != nil {
				c.last.free() // p has been shown since
			}
			c.last = p // its wl_buffer has to stay
			p.Texture.Free()
		} else {
			p.free()
		}
	}
	c.pictures = nil
}

// Released returns the pictures that were shown and have been given back
// since the last call. It is for tests that draw on them.
func (c *Chain) Released() ([]*Picture, error) {
	var ps []*Picture
	for _, p := range c.pictures {
		if p.told || p.shown == 0 {
			continue
		}
		done, err := p.released()
		if err != nil {
			return nil, err
		}
		if done {
			p.told = true
			ps = append(ps, p)
		}
	}
	return ps, nil
}
