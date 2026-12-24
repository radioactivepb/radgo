//go:build linux && (amd64 || arm64)

package present

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"slices"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Card is the part of [vulkan.Device] that a [Chain] needs.
type Card interface {
	Card() (primary, render uint64)
	Modifiers() ([]uint64, error)
	NewShared(w, h int, modifiers []uint64) (*vulkan.Shared, error)
	SyncFile(t device.Ticket) (int, error)
	// ImplicitSync reports whether the driver puts its fences into
	// dma-bufs and waits for those of others.
	ImplicitSync() bool
}

// ErrUnsupported means that this compositor and this card can't share
// pictures. The CPU renderer is for such systems.
var ErrUnsupported = errors.New("present: the compositor can't show pictures of this graphics card")

// Display is what a compositor offers for showing a card's pictures.
type Display struct {
	conn   *wayland.Conn
	dmabuf *wayland.DmabufManager
	sync   *wayland.SyncobjManager // nil without explicit synchronization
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
	return d, nil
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
	format   uint32
	node     int // of the card, -1 without explicit synchronization
	sync     *wayland.SyncobjSurface
	feedback *wayland.DmabufFeedback
	// newTimeline is another one in tests.
	newTimeline func() (timeline, error)

	table   []byte // the compositor's formats
	next    tranche
	best    []uint64 // modifiers of the tranche that is best so far
	found   bool
	mods    []uint64 // in use
	refused []uint64

	pictures []*Picture
	making   *Picture // the compositor hasn't answered yet
	err      error
	frames   uint64
	waiting  chan struct{} // closed when the waiting goroutine is to end
	ended    chan struct{} // closed when it has
}

type tranche struct {
	ours bool
	mods []uint64
}

// Picture is one of a surface's buffers.
type Picture struct {
	Texture *vulkan.Shared
	Size    image.Point

	chain    *Chain
	buffer   *wayland.Buffer
	params   *wayland.DmabufParams
	stale    []image.Rectangle // where it differs from the last frame
	shown    uint64            // number of the last frame it showed
	line     timeline
	remote   *wayland.SyncobjTimeline
	point    uint64 // the last one asked for: the compositor's release
	attached bool   // and not released yet
	told     bool   // Released has returned it
}

// NewChain makes the chain of a surface, which can't have buffers of
// another kind until Close.
func (d *Display) NewChain(card Card, s *wayland.Surface, translucent bool) (*Chain, error) {
	c := &Chain{d: d, card: card, surface: s, format: fourccXR24, node: -1}
	if translucent {
		c.format = fourccAR24
	}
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
		c.newTimeline = func() (timeline, error) { return newTimeline(c.node) }
	}
	if err := c.start(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Chain) start() error {
	can, err := c.card.Modifiers()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	if c.d.sync != nil {
		if c.sync, err = c.d.sync.GetSurface(c.surface); err != nil {
			return err
		}
	}
	if c.feedback, err = c.d.dmabuf.GetSurfaceFeedback(c.surface); err != nil {
		return err
	}
	primary, render := c.card.Card()
	f := c.feedback
	f.OnFormatTable = func(fd int, size uint32) { c.table = readTable(fd, size) }
	f.OnTrancheTargetDevice = func(dev []byte) {
		n := deviceNumber(dev)
		c.next.ours = n != 0 && (n == primary || n == render)
	}
	f.OnTrancheFormats = func(indices []byte) {
		le := binary.LittleEndian
		for ; len(indices) >= 2; indices = indices[2:] {
			i := 16 * int(le.Uint16(indices))
			if i+16 > len(c.table) || le.Uint32(c.table[i:]) != c.format {
				continue
			}
			if m := le.Uint64(c.table[i+8:]); slices.Contains(can, m) && !slices.Contains(c.refused, m) {
				c.next.mods = append(c.next.mods, m)
			}
		}
	}
	f.OnTrancheDone = func() {
		if t := c.next; !c.found && t.ours && len(t.mods) > 0 {
			c.best, c.found = t.mods, true
		}
		c.next = tranche{}
	}
	f.OnDone = func() {
		if c.found && !slices.Equal(c.best, c.mods) {
			c.mods = c.best // Next frees the pictures that have none of these
		} else if !c.found && c.mods == nil {
			c.fail(fmt.Errorf("%w: no layout in common", ErrUnsupported))
		}
		c.best, c.found, c.next = nil, false, tranche{}
	}
	return nil
}

func (c *Chain) fail(err error) {
	if c.err == nil {
		c.err = err
	}
}

func readTable(fd int, size uint32) []byte {
	defer syscall.Close(fd)
	if size == 0 || size > 1<<20 {
		return nil
	}
	b, err := syscall.Mmap(fd, 0, int(size), syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		return nil
	}
	defer syscall.Munmap(b)
	return slices.Clone(b)
}

// Next returns a picture that the caller may draw on. It is nil without an
// error if there is none yet: dispatch the connection and ask again. An
// error means that this chain won't work any more.
func (c *Chain) Next(size image.Point) (*Picture, error) {
	if c.err != nil {
		return nil, c.err
	}
	var free, old *Picture
	kept := c.pictures[:0]
	for _, p := range c.pictures {
		if p.Size != size {
			// The compositor keeps the memory for as long as it reads it.
			p.free()
			continue
		}
		done, err := p.released()
		if err != nil {
			c.fail(err)
			return nil, err
		}
		if done && (c.frames-p.shown > idleFrames || !slices.Contains(c.mods, p.Texture.Modifier)) {
			p.free()
			continue
		}
		kept = append(kept, p)
		if done && (free == nil || p.shown > free.shown) {
			free = p // the one with the least to copy
		} else if !done && (old == nil || p.shown < old.shown) {
			old = p
		}
	}
	clear(c.pictures[len(kept):])
	c.pictures = kept
	if free != nil {
		return free, nil
	}
	if m := c.making; m != nil && m.Size != size {
		m.free()
		c.making = nil
	}
	switch {
	case c.making != nil || c.mods == nil:
	case len(c.pictures) < maxPictures:
		if err := c.make(size); err != nil {
			c.fail(err)
			return nil, err
		}
	default:
		c.wakeFor(old)
	}
	return nil, nil
}

// make asks the compositor for a buffer.
func (c *Chain) make(size image.Point) error {
	t, err := c.card.NewShared(size.X, size.Y, c.mods)
	if err != nil {
		return err
	}
	p := &Picture{Texture: t, Size: size, chain: c, stale: []image.Rectangle{{Max: size}}}
	c.making = p
	if c.sync != nil {
		if p.line, err = c.newTimeline(); err != nil {
			return err
		}
		fd, err := p.line.FD()
		if err != nil {
			return err
		}
		p.remote, err = c.d.sync.ImportTimeline(fd)
		syscall.Close(fd)
		if err != nil {
			return err
		}
	}
	if p.params, err = c.d.dmabuf.CreateParams(); err != nil {
		return err
	}
	for i, a := range t.Planes {
		if err := p.params.Add(t.FD, uint32(i), a.Offset, a.Stride, t.Modifier); err != nil {
			return err
		}
	}
	p.params.OnCreated = func(b *wayland.Buffer) {
		p.params.Destroy()
		p.params, p.buffer = nil, b
		b.OnRelease = func() {
			if c.sync == nil {
				p.attached = false
			}
		}
		c.making = nil
		c.pictures = append(c.pictures, p)
	}
	p.params.OnFailed = func() {
		c.making = nil
		p.free()
		c.refused = append(c.refused, t.Modifier)
		c.mods = slices.DeleteFunc(slices.Clone(c.mods), func(m uint64) bool { return m == t.Modifier })
		if len(c.mods) == 0 {
			c.fail(fmt.Errorf("%w: it refused every layout", ErrUnsupported))
		}
	}
	return p.params.Create(int32(size.X), int32(size.Y), c.format)
}

// released reports whether the compositor and its card are done with p.
func (p *Picture) released() (bool, error) {
	if p.chain.sync == nil {
		return !p.attached && ready(p.Texture.FD, 0), nil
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

// wakeFor wakes the connection when p is free. The compositor sends no
// event for a point on a timeline, nor for a fence in a dma-buf.
func (c *Chain) wakeFor(p *Picture) {
	if c.waiting != nil {
		select {
		case <-c.ended:
			c.waiting = nil
		default:
			return
		}
	}
	if p == nil || c.sync == nil && p.attached {
		return // wl_buffer.release will wake it
	}
	const turn = 50 * time.Millisecond
	wait := func() bool { return ready(p.Texture.FD, turn) }
	if c.sync != nil {
		line, point := p.line, p.point
		wait = func() bool { done, err := line.Wait(point, turn); return done || err != nil }
	}
	stop, ended := make(chan struct{}), make(chan struct{})
	c.waiting, c.ended = stop, ended
	go func() {
		defer close(ended)
		for !wait() {
			select {
			case <-stop:
				return
			default:
			}
		}
		c.d.conn.Wake()
	}()
}

// stopWaiting ends the waiting goroutine, which uses a picture.
func (c *Chain) stopWaiting() {
	if c.waiting != nil {
		close(c.waiting)
		<-c.ended
		c.waiting = nil
	}
}

// Copy adds the operations to f that make p equal to src, the surface's
// whole picture, when only damage has changed in src since the last frame.
func (c *Chain) Copy(f *device.Frame, p *Picture, src device.Texture, damage []image.Rectangle) {
	for _, q := range c.pictures {
		for _, r := range damage {
			q.spoil(r)
		}
	}
	for _, r := range p.stale {
		f.Copy(p.Texture.Texture, r.Min, src, r)
	}
}

// spoil notes that r differs from the last frame.
func (p *Picture) spoil(r image.Rectangle) {
	r = r.Intersect(image.Rectangle{Max: p.Size})
	if r.Empty() {
		return
	}
	// Areas must not be copied twice, so those that overlap become one.
	for i := 0; i < len(p.stale); {
		if s := p.stale[i]; r.In(s) {
			return
		} else if r.Overlaps(s) {
			r = r.Union(s)
			p.stale = slices.Delete(p.stale, i, i+1)
			i = 0
		} else {
			i++
		}
	}
	const many = 16
	if len(p.stale) == many {
		for _, s := range p.stale {
			r = r.Union(s)
		}
		p.stale = p.stale[:0]
	}
	p.stale = append(p.stale, r)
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
	c.frames++
	p.shown, p.attached, p.told, p.stale = c.frames, true, false, p.stale[:0]
	return c.surface.Attach(p.buffer, 0, 0)
}

func (p *Picture) free() {
	p.chain.stopWaiting()
	if p.params != nil {
		p.params.Destroy()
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
	c.pictures, c.making = nil, nil
	if c.feedback != nil {
		c.feedback.Destroy()
	}
	if c.sync != nil {
		c.sync.Destroy()
	}
	if c.node >= 0 {
		syscall.Close(c.node)
	}
	c.node = -1
	c.fail(errors.New("present: the chain is closed"))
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
