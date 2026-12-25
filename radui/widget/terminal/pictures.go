package terminal

import (
	"cmp"
	"encoding/binary"
	"image"
	"math"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// Pictures: what programs show with kitty's graphics protocol, sixel and
// iTerm2's inline images. Like text of other sizes, a picture covers several
// rows, and each row draws only its own part of it, so rows can still be
// painted one by one.
//
// A picture is drawn from a copy made for it once: in the canvas's order of
// colours, and of the size it is shown at, so that painting it is copying
// pixels. Where making that copy takes longer than a frame has, another
// goroutine does it. Until it is ready the picture shown before at the same
// place stays, as when a program plays a film, or the place stays empty.

// PictureMode says whether pictures are drawn: see Options.Pictures.
//
// Experimental: new in 0.7.
type PictureMode uint8

const (
	PicturesDefault PictureMode = iota // as the package has it: hidden for now
	PicturesShown
	PicturesHidden
)

// defaultPictures is what PicturesDefault stands for.
const defaultPictures = PicturesHidden

// shows reports whether pictures are drawn.
func (m PictureMode) shows() bool {
	if m == PicturesDefault {
		m = defaultPictures
	}
	return m == PicturesShown
}

const (
	// maxPictureNow is about how many source and drawn pixels are worked on
	// within a frame: 5 to 10 ms.
	maxPictureNow = 1 << 20
	// maxPictureJobs is how many copies are made at once.
	maxPictureJobs = 2
	// maxPictureBytes bounds the copies in pixels of the screen. What does
	// not fit is drawn from the picture as the program sent it, of which
	// the screen has at most vt.DefaultMaxImageBytes.
	maxPictureBytes = 128 << 20
	// maxPictureArea is how many pixels of pictures, one above the other,
	// are painted for each pixel of the view. Pictures below that are left
	// out.
	maxPictureArea = 16
	// maxCovers is for how many pictures it is looked up what they hide.
	maxCovers = 16
	// maxIdlePictures is how many bytes of copies are kept that are not in
	// view, and maxIdleSyncs for how many refreshes.
	maxIdlePictures = 32 << 20
	maxIdleSyncs    = 1000
	// minFrameGap bounds how often an animation is looked at.
	minFrameGap = 15 * time.Millisecond
	// belowBackground: pictures with a lower z go under the cells'
	// backgrounds too, as kitty has it.
	belowBackground = math.MinInt32 / 2
)

// pictures is what a core knows about the pictures in view.
type pictures struct {
	views  []pictureView
	cached map[pictureKey]*picture
	places map[picturePlace]standIn
	covers []image.Rectangle
	gen    uint64 // counts syncPictures
	lastID uint64
	jobs   int   // copies that other goroutines make now
	wait   bool  // make all copies now
	work   int   // the pixels worked on in this syncPictures
	inView int64 // the bytes of the copies in view

	mu   sync.Mutex
	done []*picture // made by another goroutine, to be taken over

	stop func() // the timer for the next frame of an animation, on root
	root *widget.Root
	due  time.Time
}

// pictureView is a picture where it is in view.
type pictureView struct {
	line int64           // the first row
	box  image.Rectangle // in device pixels, from the first row's top and the grid's left
	z    int32
	pic  *picture
}

// pictureKey says what a copy is made from: the pixels, which vt never
// changes, the part of them that is shown, and its size on the screen.
type pictureKey struct {
	pix  *image.RGBA
	src  image.Rectangle
	w, h int
}

// picturePlace is a place on the screen and the size of the picture there. A
// virtual placement has line -1, and its ids for x and y.
type picturePlace struct {
	line int64
	x, y int
	w, h int
}

// standIn is the picture last shown at a place, and pictures.gen of then. It
// stays until the next one there is ready.
type standIn struct {
	pic *picture
	gen uint64
}

// picture is a copy of a picture.
type picture struct {
	key   pictureKey
	id    uint64
	place picturePlace
	// s is nil until the copy is made. It has the size of key, or that of
	// key.src when whole is set.
	s       *gfx.Surface
	whole   bool
	opaque  bool // nothing shows through it
	started bool // another goroutine makes it
	ready   bool
	used    uint64 // pictures.gen when it was last in view
}

// bytes is how much memory p holds, with the program's picture.
func (p *picture) bytes() int {
	n := len(p.key.pix.Pix)
	if p.whole {
		return n + 4*p.key.src.Dx()*p.key.src.Dy()
	}
	return n + 4*p.key.w*p.key.h
}

// make makes the copy.
func (p *picture) make() {
	s := surfaceOf(p.key.pix, p.key.src)
	if w, h := p.key.w, p.key.h; !p.whole && (s.W != w || s.H != h) {
		s = gfx.Resize(s, w, h, gfx.ResampleArea)
	}
	p.s, p.opaque = s, true
	for y := 0; y < s.H && p.opaque; y++ {
		row := s.Pix[y*s.Stride:][:4*s.W]
		for i := 3; i < len(row); i += 4 {
			if row[i] != 255 {
				p.opaque = false
				break
			}
		}
	}
}

// surfaceOf copies the part r of p, whose pixels are premultiplied.
func surfaceOf(p *image.RGBA, r image.Rectangle) *gfx.Surface {
	r = r.Intersect(p.Rect)
	s := gfx.NewSurface(r.Dx(), r.Dy())
	for y := range s.H {
		from := p.Pix[p.PixOffset(r.Min.X, r.Min.Y+y):][:4*s.W]
		to := s.Pix[y*s.Stride:][:4*s.W]
		for i := 0; i+4 <= len(from); i += 4 {
			v := binary.LittleEndian.Uint32(from[i:])
			binary.LittleEndian.PutUint32(to[i:], v&0xff00ff00|v&0xff<<16|v>>16&0xff)
		}
	}
	return s
}

// syncPictures works out which pictures are in view, and has made what is
// needed to show them. With wait it does not return before all of them are
// ready, for a canvas that is painted once.
func (c *core) syncPictures(wait bool) {
	if !c.opt.Pictures.shows() {
		return
	}
	ps := &c.pics
	ps.gen++
	ps.wait, ps.work, ps.inView = wait, 0, 0
	ps.takeDone()
	c.syncFrames()
	clear(ps.views)
	ps.views = ps.views[:0]
	first := c.firstShown()
	offset := int(c.scr.LastLine() - int64(c.rows) + 1 - first)
	images := c.scr.Images(offset)
	if c.frac > 0 && offset > 0 {
		// Those that start on the row partly shown at the bottom.
		for _, v := range c.scr.Images(offset - 1) {
			if v.Row == c.rows-1 {
				v.Row = c.rows
				images = append(images, v)
			}
		}
		slices.SortStableFunc(images, func(a, b vt.ImageView) int { return cmp.Compare(a.Z, b.Z) })
	}
	view := image.Rect(0, 0, c.cols*c.cellPx[0], (c.rows+1)*c.cellPx[1])
	left := maxPictureArea * int64(view.Dx()) * int64(view.Dy())
	covers := ps.covers[:0]
	// From the top down, to leave out what is hidden: a film can be one
	// picture upon another.
next:
	for _, v := range slices.Backward(images) {
		x, line := v.Col*c.cellPx[0]+v.X, first+int64(v.Row)
		box := image.Rect(x, v.Y, x+v.W, v.Y+v.H)
		in := box.Add(image.Pt(0, v.Row*c.cellPx[1])).Intersect(view)
		for _, r := range covers {
			if in.In(r) {
				continue next
			}
		}
		if left -= int64(in.Dx()) * int64(in.Dy()); left < 0 {
			break
		}
		at := picturePlace{line: line, x: x, y: v.Y, w: v.W, h: v.H}
		pic := c.picture(pictureKey{v.Image.Pix, v.Src, v.W, v.H}, at)
		if pic == nil {
			continue
		}
		ps.views = append(ps.views, pictureView{line: line, box: box, z: v.Z, pic: pic})
		if pic.opaque && len(covers) < maxCovers {
			covers = append(covers, in)
		}
	}
	slices.Reverse(ps.views)
	ps.covers = covers
}

// picture returns the copy for k, or what stands for it at the place until
// it is ready, which can be nil.
func (c *core) picture(k pictureKey, at picturePlace) *picture {
	ps := &c.pics
	p := ps.cached[k]
	if p == nil || ps.wait && p.started {
		if k.w <= 0 || k.h <= 0 || k.src.Empty() {
			return nil
		}
		ps.lastID++
		p = &picture{key: k, id: ps.lastID, place: at}
		size := 4 * int64(k.w) * int64(k.h)
		view := 4 * int64(c.cols*c.cellPx[0]) * int64(c.rows*c.cellPx[1])
		p.whole = size > 4*view || ps.inView+size > maxPictureBytes
		if ps.cached == nil {
			ps.cached, ps.places = map[pictureKey]*picture{}, map[picturePlace]standIn{}
		}
		ps.cached[k] = p
	}
	if p.used != ps.gen {
		p.used = ps.gen
		if !p.whole {
			ps.inView += 4 * int64(k.w) * int64(k.h)
		}
	}
	if !p.ready && !p.started {
		work := k.src.Dx() * k.src.Dy()
		if !p.whole && k.src.Size() != image.Pt(k.w, k.h) {
			work += k.w * k.h
		}
		root := c.base.Root()
		switch {
		case ps.wait || root == nil || ps.work+work <= maxPictureNow:
			ps.work += work
			p.make()
			p.ready = true
		case ps.jobs < maxPictureJobs:
			ps.jobs++
			p.started = true
			go func() {
				p.make()
				ps.mu.Lock()
				ps.done = append(ps.done, p)
				ps.mu.Unlock()
				root.Post(c.refresh)
			}()
		}
	}
	last := ps.places[at]
	if p.ready {
		if last.gen != ps.gen { // or it is of a picture above this one
			ps.places[at] = standIn{p, ps.gen}
		}
		return p
	}
	if last.pic != nil {
		last.pic.used = ps.gen
		ps.places[at] = standIn{last.pic, ps.gen}
	}
	return last.pic
}

// takeDone takes over the copies made by other goroutines, and lets go of
// those not in view for a while.
func (ps *pictures) takeDone() {
	ps.mu.Lock()
	done := ps.done
	ps.done = nil
	ps.mu.Unlock()
	for _, p := range done {
		ps.jobs--
		p.started, p.ready = false, true
		// Even if it is not the latest any more, so that a film that is
		// too fast still moves.
		if last := ps.places[p.place]; ps.places != nil && (last.pic == nil || last.pic.id < p.id) {
			p.used = ps.gen
			ps.places[p.place] = standIn{p, ps.gen - 1}
		}
	}
	for at, last := range ps.places {
		if last.gen+2 < ps.gen {
			delete(ps.places, at)
		}
	}
	idle := 0
	for k, p := range ps.cached {
		if p.used+1 < ps.gen {
			if idle += p.bytes(); idle > maxIdlePictures || p.used+maxIdleSyncs < ps.gen {
				delete(ps.cached, k)
			}
		}
	}
}

// syncFrames shows the frames of animations that are due, and comes back for
// the next one.
func (c *core) syncFrames() {
	ps, r := &c.pics, c.base.Root()
	now := time.Now()
	next, _ := c.scr.Animate(now)
	if ps.stop != nil && ps.root == r && next.Equal(ps.due) {
		return
	}
	if ps.stop != nil {
		ps.stop()
		ps.stop = nil
	}
	ps.root, ps.due = r, next
	if next.IsZero() || r == nil {
		return
	}
	ps.stop = r.After(max(next.Sub(now), minFrameGap), func() {
		ps.stop = nil
		if c.base.Root() == r {
			c.refresh()
		}
	})
}

// dropPictures lets go of all copies and stops animations.
func (c *core) dropPictures() {
	ps := &c.pics
	ps.views, ps.cached, ps.places = nil, nil, nil
	if ps.stop != nil {
		ps.stop()
		ps.stop = nil
	}
}

// mix64 mixes v into the hash h.
func mix64(h, v uint64) uint64 {
	h = (h ^ v) * 0x100000001b3
	return h ^ h>>29
}

// picturesKey says what line ln shows of pictures, 0 for nothing.
func (c *core) picturesKey(ln int64) (h uint64) {
	if !c.opt.Pictures.shows() {
		return 0
	}
	ch := c.cellPx[1]
	for i := range c.pics.views {
		v := &c.pics.views[i]
		if top := int(ln-v.line) * ch; ln >= v.line && top < v.box.Max.Y {
			layer := 0
			if v.z < 0 {
				layer = 1
			}
			if v.z < belowBackground {
				layer = 2
			}
			h = mix64(mix64(h, v.pic.id), uint64(top)<<34|uint64(layer)<<32|uint64(uint32(v.box.Min.X)))
			h = mix64(mix64(h, uint64(v.box.Min.Y)), uint64(v.box.Dx())<<32|uint64(v.box.Dy()))
		}
	}
	for _, v := range c.scr.Placeholders(c.scr.AbsLine(ln)) {
		if pic, _ := c.placeholder(v.P); pic != nil {
			h = mix64(mix64(h, pic.id), uint64(v.Col)<<32|uint64(v.PR)<<16|uint64(v.PC))
		}
	}
	return h
}

// placeholder returns the picture of a virtual placement, and where it is in
// the placement's grid of cells.
func (c *core) placeholder(p *vt.Placement) (*picture, image.Rectangle) {
	w, h, x, y := vt.FitPlaceholder(p, c.cellPx[0], c.cellPx[1])
	at := picturePlace{line: -1, x: int(p.Image.ID), y: int(p.ID), w: w, h: h}
	return c.picture(pictureKey{p.Image.Pix, p.Src, w, h}, at), image.Rect(x, y, x+w, y+h)
}

// paintPictures draws what line ln, whose top is at y, shows of the pictures
// with a z from lo to hi. The canvas has the px transform and is clipped to
// the row.
func (c *core) paintPictures(p *widget.Painter, ps *paintState, ln int64, y int, lo, hi int64) {
	for i := range c.pics.views {
		v := &c.pics.views[i]
		if ln < v.line || int64(v.z) < lo || int64(v.z) > hi {
			continue
		}
		top := int(ln-v.line) * ps.h
		r := v.box.Add(image.Pt(0, y-top))
		if r.Max.Y > y && r.Min.Y < y+ps.h && r.Min.X < ps.clip.Max.X && r.Max.X > ps.clip.Min.X {
			p.Canvas.DrawImage(v.pic.s, gfx.RectFrom(r))
		}
	}
}

// paintPlaceholders draws the pieces of pictures that the cells of a row at y
// stand for.
func (c *core) paintPlaceholders(p *widget.Painter, ps *paintState, line []vt.Cell, y int) {
	if !c.opt.Pictures.shows() {
		return
	}
	cells := c.scr.Placeholders(line)
	for i := 0; i < len(cells); {
		a, n := cells[i], 1
		for i+n < len(cells) && cells[i+n].P == a.P && cells[i+n].PR == a.PR && cells[i+n].PC == a.PC+n && cells[i+n].Col == a.Col+n {
			n++
		}
		i += n
		pic, box := c.placeholder(a.P)
		x := a.Col * ps.w
		if pic == nil || x >= ps.clip.Max.X || x+n*ps.w <= ps.clip.Min.X {
			continue
		}
		p.Save()
		p.Canvas.ClipRect(gfx.RectFrom(image.Rect(x, y, x+n*ps.w, y+ps.h)))
		p.Canvas.DrawImage(pic.s, gfx.RectFrom(box.Add(image.Pt(x-a.PC*ps.w, y-a.PR*ps.h))))
		p.Restore()
	}
}
