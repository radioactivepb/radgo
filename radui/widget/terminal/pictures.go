package terminal

import (
	"cmp"
	"encoding/binary"
	"image"
	"math"
	"slices"
	"sync"
	"time"
	"weak"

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
	PicturesDefault PictureMode = iota // as the package has it: shown
	PicturesShown
	PicturesHidden
)

// defaultPictures is what PicturesDefault stands for.
const defaultPictures = PicturesShown

// shows reports whether pictures are drawn.
func (m PictureMode) shows() bool {
	if m == PicturesDefault {
		m = defaultPictures
	}
	return m == PicturesShown
}

const (
	// maxPictureNow is about how many source and drawn pixels are worked on
	// within a frame (see pictureWork): 5 to 10 ms.
	maxPictureNow = 1 << 20
	// maxPictureWait is the same for a canvas that is painted once. What
	// comes after is left out: a second or more has gone by then.
	maxPictureWait = 256 << 20
	// maxPictureJobs is how many copies are made at once.
	maxPictureJobs = 2
	// maxPictureBytes bounds all copies together. To make room, those drawn
	// least recently go first. A picture that does not fit in the size of the
	// screen is drawn from a copy of its own size, and one that does not fit
	// so either is left out.
	maxPictureBytes = 128 << 20
	// pictureCost is what a copy takes besides its pixels, at most.
	pictureCost = 512
	// maxPictureArea is how many pixels of pictures, one above the other,
	// are painted for each pixel of the view. Pictures below that are left
	// out. Painting one of the size of a large view takes about 15 ms
	// without a GPU.
	maxPictureArea = 4
	// maxCovers is for how many pictures it is looked up what they hide.
	maxCovers = 16
	// maxIdlePictures is how many bytes of copies are kept that are not in
	// view, and maxIdleSyncs for how many refreshes.
	maxIdlePictures = 32 << 20
	maxIdleSyncs    = 1000
	// minFrameGap bounds how often an animation is looked at, besides
	// pictures.paint.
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
	work   int64 // the pixels worked on in this syncPictures
	inView int64 // the bytes of the copies that this syncPictures wants
	held   int64 // the bytes of all copies, also of those being made

	old     []*picture     // see room
	oldGen  uint64         // pictures.gen of old
	running sync.WaitGroup // the jobs

	mu   sync.Mutex
	done []*picture // made by another goroutine, to be taken over

	stop func() // the timer for the next frame of an animation, on root
	root *widget.Root
	due  time.Time

	// paint is how long the last paint took. The next frame of an animation
	// comes no sooner than after twice that, so that at least half of the
	// time is left for all else in the window.
	paint time.Duration
}

// pictureView is a picture where it is in view.
type pictureView struct {
	line int64           // the first row
	box  image.Rectangle // in device pixels, from the first row's top and the grid's left
	z    int32
	pic  *picture
}

// pictureKey says what a copy is made from: the pixels, which vt never
// changes, the part of them that is shown, and the copy's size. It does not
// keep pixels in memory that vt has let go of.
type pictureKey struct {
	pix  weak.Pointer[image.RGBA]
	src  image.Rectangle
	w, h int
}

// bytes is how much memory the copy takes.
func (k pictureKey) bytes() int64 { return 4*int64(k.w)*int64(k.h) + pictureCost }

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
	key     pictureKey
	id      uint64
	place   picturePlace
	s       *gfx.Surface // nil unless ready
	opaque  bool         // nothing shows through it
	started bool         // another goroutine makes it
	ready   bool
	used    uint64 // pictures.gen when it was last in view
	wanted  uint64 // pictures.gen when it was last counted in inView
}

// make makes the copy, from the program's picture.
func (p *picture) make(pix *image.RGBA) {
	s := surfaceOf(pix, p.key.src)
	steps, n := resizeSteps(image.Pt(s.W, s.H), image.Pt(p.key.w, p.key.h))
	for _, z := range steps[:n] {
		s = gfx.Resize(s, z.X, z.Y, gfx.ResampleArea)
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

// resizeSteps returns the n sizes that a picture is brought to, one after the
// other, to get from one size to another. gfx.Resize reads whole rows of the
// source for each row it makes, so a picture that gets narrower and taller
// gets narrower first where that is much to read.
func resizeSteps(from, to image.Point) (steps [2]image.Point, n int) {
	if from == to {
		return steps, 0
	}
	if to.X < from.X && to.Y > from.Y && int64(from.X)*int64(to.Y) > maxPictureNow {
		return [2]image.Point{{X: to.X, Y: from.Y}, to}, 2
	}
	return [2]image.Point{to}, 1
}

// pictureWork is about how many pixels are read and written to make a copy.
func pictureWork(from, to image.Point) int64 {
	steps, n := resizeSteps(from, to)
	if n == 0 {
		return int64(from.X) * int64(from.Y)
	}
	work := int64(0)
	for _, z := range steps[:n] {
		work += int64(from.X)*int64(max(from.Y, z.Y)) + int64(z.X)*int64(z.Y)
		from = z
	}
	return work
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
	if wait {
		ps.running.Wait()
	}
	ps.takeDone()
	c.syncFrames()
	clear(ps.views)
	ps.views = ps.views[:0]
	first := c.firstShown()
	offset := int(c.scr.LastLine() - int64(c.rows) + 1 - first)
	images := c.scr.Images(offset)
	if c.frac > 0 && offset > 0 {
		images = addBottomRow(images, c.scr.Images(offset-1), c.rows)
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
		pic := c.picture(pictureKey{weak.Make(v.Image.Pix), v.Src, v.W, v.H}, at)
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

// addBottomRow adds to images those of next that start on the row that is
// partly shown below the last one. next are the images in view one row further
// down. Both are in the order to draw them in, which the result keeps.
func addBottomRow(images, next []vt.ImageView, rows int) []vt.ImageView {
	var out []vt.ImageView
	add := func(until *vt.Placement) {
		for len(next) > 0 && next[0].Placement != until {
			if v := next[0]; v.Row == rows-1 {
				v.Row = rows
				out = append(out, v)
			}
			next = next[1:]
		}
	}
	for _, v := range images {
		if v.Row+v.Rows > 1 { // so it is in next too
			add(v.Placement)
		}
		out = append(out, v)
	}
	add(nil)
	return out
}

// picture returns the copy for k, or what stands for it at the place until
// it is ready. It is nil if there is none yet, or no room for it.
func (c *core) picture(k pictureKey, at picturePlace) *picture {
	ps := &c.pics
	pix := k.pix.Value()
	if pix == nil || k.w <= 0 || k.h <= 0 || k.src.Empty() {
		return nil
	}
	view := int64(c.cols*c.cellPx[0]) * int64(c.rows*c.cellPx[1])
	if int64(k.w)*int64(k.h) > 4*view || !ps.fits(k) {
		if k.w, k.h = k.src.Dx(), k.src.Dy(); !ps.fits(k) {
			return nil
		}
	}
	p := ps.cached[k]
	if p == nil {
		ps.lastID++
		p = &picture{key: k, id: ps.lastID, place: at}
		if ps.cached == nil {
			ps.cached = map[pictureKey]*picture{}
		}
		if ps.places == nil {
			ps.places = map[picturePlace]standIn{}
		}
		ps.cached[k] = p
	}
	if p.used = ps.gen; p.wanted != ps.gen {
		p.wanted = ps.gen
		ps.inView += k.bytes()
	}
	if !p.ready && !p.started {
		work := pictureWork(k.src.Size(), image.Pt(k.w, k.h))
		root := c.base.Root()
		now := ps.wait || root == nil
		most := int64(maxPictureNow)
		if now {
			most = maxPictureWait
		}
		inTime := ps.work+work <= most
		switch {
		case !inTime && (now || ps.jobs >= maxPictureJobs):
		case !ps.room(k.bytes()): // until a job ends
		case inTime:
			ps.work += work
			ps.held += k.bytes()
			p.make(pix)
			p.ready = true
		default:
			ps.jobs++
			ps.held += k.bytes()
			p.started = true
			ps.running.Add(1)
			go func() {
				p.make(pix)
				ps.mu.Lock()
				ps.done = append(ps.done, p)
				ps.mu.Unlock()
				ps.running.Done()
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
	if last.pic == nil || !last.pic.ready {
		return nil
	}
	last.pic.used = ps.gen
	ps.places[at] = standIn{last.pic, ps.gen}
	return last.pic
}

// fits reports whether the copy for k fits with those wanted before it.
func (ps *pictures) fits(k pictureKey) bool {
	p := ps.cached[k]
	return p != nil && p.wanted == ps.gen || ps.inView+k.bytes() <= maxPictureBytes
}

// room lets go of copies not in view until there is room for n bytes, and
// reports whether there is.
func (ps *pictures) room(n int64) bool {
	if ps.held+n > maxPictureBytes && ps.oldGen != ps.gen {
		ps.oldGen, ps.old = ps.gen, ps.unused(ps.gen)
	}
	for ps.held+n > maxPictureBytes && len(ps.old) > 0 {
		if p := ps.old[0]; p.used < ps.gen { // or it is in view after all
			ps.drop(p)
		}
		ps.old = ps.old[1:]
	}
	return ps.held+n <= maxPictureBytes
}

// unused returns the copies last in view before gen, the least recent first.
func (ps *pictures) unused(gen uint64) (old []*picture) {
	for _, p := range ps.cached {
		if p.ready && p.used < gen {
			old = append(old, p)
		}
	}
	slices.SortFunc(old, func(a, b *picture) int {
		return cmp.Or(cmp.Compare(a.used, b.used), cmp.Compare(a.id, b.id))
	})
	return old
}

// drop lets go of a copy that is ready.
func (ps *pictures) drop(p *picture) {
	delete(ps.cached, p.key)
	ps.held -= p.key.bytes()
	p.s, p.ready = nil, false // places can still have it
}

// takeDone takes over the copies made by other goroutines, and lets go of
// those not in view for a while.
func (ps *pictures) takeDone() {
	ps.mu.Lock()
	done := ps.done
	ps.done = nil
	ps.mu.Unlock()
	ps.old = nil
	for _, p := range done {
		ps.jobs--
		p.started, p.ready = false, true
		if ps.cached[p.key] != p { // dropPictures was called meanwhile
			ps.held -= p.key.bytes()
			continue
		}
		// Even if it is not the latest any more, so that a film that is
		// too fast still moves.
		if last := ps.places[p.place]; last.pic == nil || last.pic.id < p.id {
			p.used = ps.gen - 1
			ps.places[p.place] = standIn{p, ps.gen - 1}
		}
	}
	for at, last := range ps.places {
		if last.gen+2 < ps.gen {
			delete(ps.places, at)
		}
	}
	idle := int64(0)
	for k, p := range ps.cached {
		switch {
		case p.started || p.used+1 >= ps.gen:
		case !p.ready:
			delete(ps.cached, k)
		case p.used+maxIdleSyncs < ps.gen:
			ps.drop(p)
		default:
			idle += k.bytes()
		}
	}
	if idle > maxIdlePictures {
		for _, p := range ps.unused(ps.gen - 1) {
			if idle <= maxIdlePictures {
				break
			}
			idle -= p.key.bytes()
			ps.drop(p)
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
	ps.stop = r.After(max(next.Sub(now), minFrameGap, 2*ps.paint), func() {
		ps.stop = nil
		if c.base.Root() == r {
			c.refresh()
		}
	})
}

// dropPictures lets go of all copies and stops animations.
func (c *core) dropPictures() {
	ps := &c.pics
	for _, p := range ps.cached {
		if p.ready {
			ps.drop(p)
		}
	}
	ps.views, ps.cached, ps.places, ps.old = nil, nil, nil, nil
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
	return c.picture(pictureKey{weak.Make(p.Image.Pix), p.Src, w, h}, at), image.Rect(x, y, x+w, y+h)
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
