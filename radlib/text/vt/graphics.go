package vt

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Image is a picture a program sent with the kitty graphics protocol or
// sixel. Pix is premultiplied.
type Image struct {
	ID     uint32
	Number uint32
	// Pix is the frame shown. It must not be modified. When the pixels
	// change it is another *image.RGBA.
	Pix *image.RGBA

	animation *animation // frames, once a=f adds some (animation.go)

	// own says that no program knows the image by an id or a number, so it
	// goes with its last placement.
	own             bool
	placed, virtual int    // how many placements show it
	older, newer    *Image // the images kept, in the order they came
	order           uint64 // see graphics.order
	alt             bool   // on which screen it came, or was last placed
	cleared         bool   // it went with a clear of the screen
}

// Animated reports whether the image has frames to show in turn.
func (img *Image) Animated() bool { return img.animation != nil && len(img.animation.frames) > 1 }

// Placement shows (part of) an image at a cell. Its line is a stable line
// number, so it scrolls with the text. One that a program placed relative to
// another (kitty graphics P=) goes where that one goes, and away with it.
type Placement struct {
	Image *Image
	ID    uint32
	Src   image.Rectangle // part of the image to show
	W, H  int             // size on screen in pixels
	X, Y  int             // pixel offset inside the first cell
	Z     int32
	Cols  int // cells covered
	Rows  int
	line  int64
	// Col is the column of the first cell. It is negative for one that is
	// placed relative to another (kitty graphics P=) and starts left of the
	// screen.
	Col   int
	order uint64 // see graphics.order
	alt   bool
	grid  bool // the program gave its size as columns and rows

	// The size and offset as placed, with the cell of that time, for
	// SetCellPixels.
	was struct {
		w, x         int
		h, y         float64 // no whole numbers once p is cut
		cellW, cellH int
	}
	// The top and bottom of Src before rounding, once a scroll region has
	// cut it (see cut).
	srcY [2]float64

	relation // to other placements (relative.go)
}

// ImageView is a placement as seen in a (possibly scrolled) view.
type ImageView struct {
	*Placement
	Row int // screen row of the top-left cell; may be negative
	// Col is its screen column in this view. It hides Placement.Col, which
	// for a placement relative to Unicode placeholders is the column in the
	// view that was asked for last.
	//
	// Experimental: new in 1.3.
	Col int
}

// DefaultMaxImageBytes is how many bytes of decoded pixels (frames
// included) a screen keeps for all its images together, when
// Options.MaxImageBytes is zero. Past it the oldest images are dropped.
// One image, as RGBA at 4 bytes a pixel, may take at most all of that
// budget, this or Options.MaxImageBytes; a larger one is refused before
// it is decoded.
const DefaultMaxImageBytes = 64 << 20

const (
	// maxImageSide bounds either side of one image, in pixels. The real
	// bound is the byte limit (see imageLimit): 10000 x 10000 x 4 is past
	// the default one, so there this only stops very thin images.
	maxImageSide  = 10000
	maxPayload    = 64 << 20 // bytes of one transmitted (decoded) image, at least: see dataLimit
	maxImages     = 4096     // images kept; past it the oldest are dropped
	maxPlacements = 4096     // placements, and virtual ones, each
	maxPlaceCells = 1000     // columns or rows asked for one placement
	maxCellPixels = 1024     // either side of a cell (SetCellPixels)
	// maxKittyCtrl is room for the control data of a kitty command.
	maxKittyCtrl = 64 << 10
	// maxKittyInt bounds every number in a kitty graphics command, so sums
	// of two stay inside an int on 32-bit systems.
	maxKittyInt = 1 << 30
)

// mulDiv returns a*b/c without overflowing an int on 32-bit systems,
// clamped to maxKittyInt. c must not be zero.
func mulDiv(a, b, c int) int {
	v := int64(a) * int64(b) / int64(c)
	return int(max(min(v, maxKittyInt), -maxKittyInt))
}

// scaled is mulDiv for an a that need not be a whole number.
func scaled(a float64, b, c int) int {
	return int(max(min(a*float64(b)/float64(c), maxKittyInt), -maxKittyInt))
}

type graphics struct {
	images     map[uint32]*Image
	placements []*Placement
	relative   []*Placement // those with a parent (see relative.go)
	// virtual placements (U=1) aren't drawn where they were made: cells
	// of the placeholder character U+10EEEE show them (see placeholder.go).
	virtual []*Placement
	// byID finds a virtual placement; nil until it is needed after a
	// change (see findVirtual).
	byID   map[virtualKey]*Placement
	nextID uint32
	// order counts images and placements as they come. Of two placements
	// with the same z the one of the later image is above, as in kitty. An
	// image sent again with its id keeps its place, as does a placement.
	order   uint64
	bytes   int
	dropped int64  // see DroppedImageBytes
	oldest  *Image // of images, linked by Image.newer
	newest  *Image
	work    imageWork
	reads   fileReads
	empty   emptyRows

	// A chunked (m=1) transmission in progress.
	pending    *kittyCmd
	pendingBuf []byte
	marked     bool       // addChunk has marked the ends of parts
	whole      bool       // and must not
	file       *itermFile // a file arriving in parts (iterm.go)
}

// emptyRows are screen rows in which shiftPlacements found no image. What
// adds a placement, or changes the line of one, must reset it.
type emptyRows struct {
	known, alt, down bool
	base             int64 // the line number of the first row
	rows, top, bot   int
	left, right      int
}

// SetCellPixels tells the screen the size of a cell in pixels, so images
// can be sized in cells and size queries answered. Images that are shown
// already get larger or smaller with the cells, so that they stay on the
// cells they cover. Until it is called a cell is 8 by 16 pixels. Each side is
// limited to 1 to 1024.
func (s *Screen) SetCellPixels(w, h int) {
	w, h = min(max(w, 1), maxCellPixels), min(max(h, 1), maxCellPixels)
	if w == s.cellW && h == s.cellH {
		return
	}
	s.cellW, s.cellH = w, h
	for _, p := range s.gfx.placements {
		p.scale(w, h)
	}
	for _, p := range s.gfx.relative {
		p.scale(w, h)
	}
	if len(s.gfx.placements)+len(s.gfx.virtual) > 0 {
		s.markAllDirty()
	}
}

// scale fits p to cells of another size. A picture keeps its proportions,
// unless the program gave it a number of columns and rows to fill.
func (p *Placement) scale(cellW, cellH int) {
	o := &p.was
	nw, dw, nh, dh := cellW, o.cellW, cellH, o.cellH
	if !p.grid {
		if cellW*o.cellH < cellH*o.cellW {
			nh, dh = nw, dw
		} else {
			nw, dw = nh, dh
		}
	}
	p.X, p.Y = mulDiv(o.x, cellW, o.cellW), scaled(o.y, cellH, o.cellH)
	p.W, p.H = max(mulDiv(o.w, nw, dw), 1), max(scaled(o.h, nh, dh), 1)
}

// DroppedImageBytes counts the bytes of decoded pixels, frames included, of
// all images that the screen has let go of since it was made: deleted by the
// program, cleared away, pushed out by newer ones, or replaced by an edit of a
// frame. It only grows. (What a front end still holds of them, such as a
// [Placement], keeps their memory.)
//
// The Go runtime collects when more memory is asked for, so a program with
// nothing to do keeps such pixels. One that sees this number grow by a lot
// can call [runtime/debug.FreeOSMemory] when it is idle.
//
// Experimental: new in 1.0.
func (s *Screen) DroppedImageBytes() int64 { return s.gfx.dropped }

// Images returns the placements visible in a view scrolled back by offset,
// from the lowest to the topmost: by z, and with the same z in the order
// in which the program first sent the images, as in kitty. The placements and
// images belong to the Screen: only read them, and only until the next call
// that changes it. A placement has the same pointer in every call while it
// exists, so a front end can keep what it has scaled by it.
func (s *Screen) Images(offset int) []ImageView {
	s.dropScrolledOff()
	var out []ImageView
	add := func(p *Placement) {
		if p.alt != s.modes.AltScreen {
			return
		}
		row := s.PosToView(Pos{Line: p.line}, offset)
		if row+p.Rows <= 0 || row >= s.rows {
			return
		}
		out = append(out, ImageView{p, row, p.Col})
	}
	for _, p := range s.gfx.placements {
		add(p)
	}
	s.locate(offset, func(p *Placement, ok bool) {
		if ok && p.Col < s.cols && p.Col+p.Cols > 0 {
			add(p)
		}
	})
	slices.SortFunc(out, func(a, b ImageView) int { return a.Compare(b.Placement) })
	return out
}

// Compare says whether p is drawn below q (negative) or above it
// (positive), as Screen.Images orders them.
//
// Experimental: new in 1.0.
func (p *Placement) Compare(q *Placement) int {
	return cmp.Or(cmp.Compare(p.Z, q.Z), cmp.Compare(p.Image.order, q.Image.order), cmp.Compare(p.order, q.order))
}

// dropScrolledOff forgets placements whose lines left the history.
func (s *Screen) dropScrolledOff() {
	oldest := s.hist.total - int64(s.hist.n)
	s.deletePlacements(func(p *Placement) bool {
		return !p.alt && p.line+int64(p.Rows) <= oldest
	})
}

// addPlacement shows an image at a place. Past maxPlacements the oldest
// placement goes.
func (s *Screen) addPlacement(p *Placement) {
	g := &s.gfx
	g.empty = emptyRows{}
	if p.order == 0 {
		g.order++
		p.order = g.order
	}
	p.gone = false
	p.Image.placed++
	p.Image.alt = p.alt
	g.placements = append(g.placements, p)
	if len(g.placements) > maxPlacements {
		first := g.placements[0]
		s.deletePlacements(func(q *Placement) bool { return q == first })
	}
}

// deletePlacements removes the placements del reports true for, which it
// is asked once for each, and those relative to them. del is not asked for
// relative ones. An image nobody can show again goes with its last placement.
func (s *Screen) deletePlacements(del func(*Placement) bool) {
	g := &s.gfx
	n := len(g.placements)
	if g.placements = s.without(g.placements, del); len(g.placements) < n {
		s.dropOrphans()
	}
}

// shiftPlacements moves placements on screen rows top..bot by n rows (n<0 is
// up), cutting off what is pushed outside the region. Those that are only
// partly in the region stay, but one that is partly above the top of the
// screen already goes on moving up. With left and right margins only those
// move that lie between them. Relative ones go where their parents go, and are
// cut as they are.
func (s *Screen) shiftPlacements(top, bot, n int) {
	if len(s.gfx.placements) == 0 {
		return
	}
	alt := s.modes.AltScreen
	base := s.hist.total
	// Programs scroll a region line by line, mostly with the images
	// elsewhere: they need not be looked at each time.
	empty := emptyRows{true, alt, n > 0, base, s.rows, top, bot, s.left, s.right}
	if s.gfx.empty == empty {
		return
	}
	stays := func(p *Placement) bool {
		row := int(p.line - base)
		// What is gone at the top does not come back (n > 0).
		return row > bot || row < top && (top > 0 || n > 0 || row+p.Rows <= 0) ||
			row+p.Rows-1 > bot && bot < s.rows-1 || !s.moves(p)
	}
	// move moves p, and reports true if nothing of it is left.
	move := func(p *Placement) bool {
		row := int(p.line-base) + n
		if row+p.Rows-1 < top || row > bot {
			return true
		}
		p.line = base + int64(row)
		from, rows := 0, p.Rows
		if row < top && top > 0 {
			from = top - row
		}
		if bot < s.rows-1 {
			rows = min(rows, bot-row+1)
		}
		return !p.cut(from, rows, s.cellH)
	}
	// The relative ones that are in the region with their parents: worked out
	// before those move.
	along := false
	s.locateReal(func(p *Placement) {
		p.hit = !stays(p) && !stays(p.root())
		along = along || p.hit
	})
	s.deletePlacements(func(p *Placement) bool {
		if p.alt != alt || stays(p) {
			return false
		}
		empty = emptyRows{} // it moves, also into rows that were empty
		return move(p)
	})
	if along {
		s.deleteRelative(func(p *Placement) bool {
			hit := p.hit
			p.hit = false
			return hit && move(p)
		})
	}
	s.gfx.empty = empty
}

// cut leaves of p only the rows of cells from the given one up to end. It
// reports false when they show nothing of the image.
func (p *Placement) cut(from, end, cellH int) bool {
	if from <= 0 && end >= p.Rows {
		return true
	}
	top, bottom := max(p.Y, from*cellH), min(p.Y+p.H, end*cellH)
	if top >= bottom {
		return false
	}
	if p.srcY == [2]float64{} {
		p.srcY = [2]float64{float64(p.Src.Min.Y), float64(p.Src.Max.Y)}
	}
	// In fractions of a pixel: row by row, rounding would add up.
	at, scale := p.srcY[0], (p.srcY[1]-p.srcY[0])/float64(p.H)
	p.srcY = [2]float64{at + float64(top-p.Y)*scale, at + float64(bottom-p.Y)*scale}
	p.Src.Max.Y = min(int(math.Ceil(p.srcY[1])), p.Src.Max.Y)
	p.Src.Min.Y = min(int(p.srcY[0]), p.Src.Max.Y-1)
	// The size to scale from loses as much, in its own cells.
	part := p.was.h / float64(p.H)
	p.was.y = max(p.was.y+float64(top-p.Y)*part-float64(from*p.was.cellH), 0)
	p.was.h = float64(bottom-top) * part
	p.Y, p.H = top-from*cellH, bottom-top
	p.Rows, p.line = end-from, p.line+int64(from)
	p.cutTop += from
	if p.parent != nil {
		p.dy += from
	}
	return true
}

// wasNow keeps the size of p for scale.
func (p *Placement) wasNow(cellW, cellH int) {
	p.was.w, p.was.h, p.was.cellW = p.W, float64(p.H), cellW
	p.was.x, p.was.y, p.was.cellH = p.X, float64(p.Y), cellH
}

// imageLimit is the most bytes of RGBA pixels one image may take: the
// screen's whole budget, as far as maxImageSide lets an image have it.
func (s *Screen) imageLimit() int64 {
	return min(int64(s.maxImageBytes), maxImageSide*maxImageSide*4)
}

// payloadLimit is the most bytes of a file read for one image: room for the
// largest image without compression, and with a small image budget still
// maxPayload.
func (s *Screen) payloadLimit() int64 { return max(s.imageLimit(), maxPayload) }

// dataLimit is the most bytes the data of c's image may take in a command
// or inflated: maxPayload, or what its pixels need if they are not a PNG
// and need more. So only a command that asks for a large image can have a
// large one's memory (#265). limit is imageLimit.
func (c *kittyCmd) dataLimit(limit int64) int64 {
	pixels := *c
	pixels.compress = 0
	n, _ := pixels.rawSize(limit)
	return max(n, maxPayload)
}

// base64Limit is the most base64 that c may come with. zlib makes data it
// can't compress a little larger.
func (s *Screen) base64Limit(c *kittyCmd) int64 {
	if c.medium != 'd' {
		return (maxPayload + 2) / 3 * 4 // a file's name
	}
	n := c.dataLimit(s.imageLimit())
	if c.compress == 'z' && n > maxPayload {
		n += n >> 10
	}
	return (n + 2) / 3 * 4
}

// apcLimit gives a kitty command room for the image it asks for, or for
// what is still to come of one sent in chunks.
func (s *Screen) apcLimit(head []byte) int {
	if s.noPictures {
		return 0
	}
	c := s.gfx.pending
	if c == nil {
		if c, _ = cutKitty(head); c == nil || !c.sendsImage() {
			return 0
		}
	}
	return int(s.base64Limit(c)) - len(s.gfx.pendingBuf) + maxKittyCtrl
}

// fitsLimit reports whether a w by h image, at bpp bytes a pixel, is
// within limit bytes.
func fitsLimit(w, h, bpp int, limit int64) bool {
	return w > 0 && h > 0 && int64(w)*int64(h)*int64(bpp) <= limit
}

var errImageTooLarge = errors.New("EFBIG:image too large")

// addImage stores an image, evicting the oldest ones over the quota. An
// image of the same id goes, and with it where it was shown, as in kitty.
// It refuses (and returns false for) an image that alone is over the
// quota.
func (s *Screen) addImage(img *Image) bool {
	if int64(img.size()) > s.imageLimit() {
		return false
	}
	g := &s.gfx
	if g.images == nil {
		g.images = map[uint32]*Image{}
	}
	if old := g.images[img.ID]; old != nil {
		img.order = old.order
		s.deleteImage(old)
	}
	if img.order == 0 {
		g.order++
		img.order = g.order
	}
	img.alt, img.cleared = s.modes.AltScreen, false
	g.images[img.ID] = img
	g.bytes += img.size()
	if img.older = g.newest; img.older != nil {
		img.older.newer = img
	} else {
		g.oldest = img
	}
	g.newest = img
	for (g.bytes > s.maxImageBytes || len(g.images) > maxImages) && g.oldest != img {
		s.deleteImage(g.oldest)
	}
	return true
}

// newID is an id for an image that came without one: with the top bit set,
// and not one that a program has taken all the same.
func (g *graphics) newID() uint32 {
	for {
		g.nextID++
		if id := 1<<31 | g.nextID; g.images[id] == nil {
			return id
		}
	}
}

// forgetImage takes an image off the ones kept. Its placements stay.
func (g *graphics) forgetImage(img *Image) {
	if g.images[img.ID] != img {
		return
	}
	delete(g.images, img.ID)
	g.bytes -= img.size()
	g.dropped += int64(img.size())
	if img.older != nil {
		img.older.newer = img.newer
	} else {
		g.oldest = img.newer
	}
	if img.newer != nil {
		img.newer.older = img.older
	} else {
		g.newest = img.older
	}
	img.older, img.newer = nil, nil
}

// deleteImage removes an image and its placements.
func (s *Screen) deleteImage(img *Image) {
	s.gfx.forgetImage(img)
	if img.placed > 0 {
		s.markPlaced(func(p *Placement) bool { return p.Image == img })
		s.deleteAnyPlacement(func(p *Placement) bool { return p.Image == img })
	}
	if img.virtual > 0 {
		s.deleteVirtual(func(p *Placement) bool { return p.Image == img })
	}
}

// freeUnused forgets an image that has no id the program knows once it has
// no placement left.
func (s *Screen) freeUnused(img *Image) {
	if img.own && img.placed == 0 && img.virtual == 0 {
		s.gfx.forgetImage(img)
	}
}

// clearImages removes placements, on screen only or everywhere.
func (s *Screen) clearImages(all bool) {
	if all {
		g := &s.gfx
		// The rows of a clear may still hold some of them.
		for _, p := range g.placements {
			p.Image.placed = 0
		}
		for _, p := range g.relative {
			p.Image.placed = 0
		}
		for _, p := range g.virtual {
			p.Image.virtual = 0
		}
		g.placements, g.relative, g.virtual, g.byID = nil, nil, nil, nil
		g.dropped += int64(g.bytes)
		g.images, g.oldest, g.newest, g.bytes = nil, nil, nil, 0
		return
	}
	alt := s.modes.AltScreen
	base := s.hist.total
	// Virtual ones stay, for the program can write their placeholders again,
	// and so do those relative to them.
	found := false
	s.locateReal(func(p *Placement) {
		p.hit = p.line+int64(p.Rows) > base
		found = found || p.hit
	})
	if found {
		s.deleteRelative(func(p *Placement) bool { return p.hit })
	}
	s.deletePlacements(func(p *Placement) bool {
		return p.alt == alt && p.line+int64(p.Rows) > base
	})
	if !s.rep.in { // that is not the program's doing
		s.freeUnplaced(alt)
	}
}

// freeUnplaced forgets the images of a screen that nothing shows, after a
// clear of it: as in kitty also those a program knows by an id. It has
// often ended by then, and nobody else would delete them.
func (s *Screen) freeUnplaced(alt bool) {
	for img := s.gfx.oldest; img != nil; {
		next := img.newer
		if img.alt == alt && img.placed == 0 && img.virtual == 0 {
			s.gfx.forgetImage(img)
			img.cleared = true
		}
		img = next
	}
}

// place puts img at the cursor and moves the cursor past it unless
// stay is set. It reports false, and does nothing, when that would scroll
// more rows than the work budget has left.
func (s *Screen) place(p *Placement, stay bool) bool {
	s.setSize(p)
	if !stay && !s.chargeWork(s.scrollWork(p.Rows-1)) {
		return false
	}
	if stay {
		s.show(p, 0)
		return true
	}
	s.show(p, p.Rows-1)
	s.dirty[s.cur.y] = true
	s.cur.x = min(s.cur.x+p.Cols, s.edge())
	s.cur.wrapNext = false
	return true
}

// setSize works out what p leaves open of its size from the part of the image it
// shows.
func (s *Screen) setSize(p *Placement) {
	if p.W <= 0 || p.H <= 0 {
		p.W, p.H = p.Src.Dx(), p.Src.Dy()
	}
	if p.Cols <= 0 {
		p.Cols = (p.X + p.W + s.cellW - 1) / s.cellW
	}
	if p.Rows <= 0 {
		p.Rows = (p.Y + p.H + s.cellH - 1) / s.cellH
	}
}

// show puts p, which has its size, at the cursor and moves the cursor down
// that many rows. What the region scrolls up for that takes the image with
// it, also when that did not fit into the region before: it is cut at the
// region's top.
func (s *Screen) show(p *Placement, down int) {
	s.repaintSettle()
	p.Col = s.cur.x
	p.alt = s.modes.AltScreen
	p.wasNow(s.cellW, s.cellH)
	p.coming = true
	s.replace(p)
	y, cut := s.cur.y, 0
	s.indexN(down)
	p.coming = false
	if y >= s.top && y <= s.bot && s.inColumns() && s.moves(p) {
		y -= down - (s.cur.y - y)
		cut = s.top - y
	}
	p.line = s.hist.total + int64(y)
	gone := y+p.Rows <= 0 && (s.buf != s.primary || s.margined()) // and not into the history
	if gone || s.top > 0 && !p.cut(cut, p.Rows, s.cellH) {
		s.freeUnused(p.Image)
		p.gone = true
		s.dropOrphans() // which it had from the one it replaced
		return
	}
	s.addPlacement(p)
	for y = max(y, 0); y < min(int(p.line-s.hist.total)+p.Rows, s.rows); y++ {
		s.dirty[y] = true
	}
}

// --- kitty graphics protocol ------------------------------------------------

type kittyCmd struct {
	action    byte // t T p d q
	format    int  // 24, 32, 100
	medium    byte // d f t s
	more      bool
	quiet     int
	compress  byte
	id, num   uint32
	pid       uint32
	w, h      int // s, v: raw image size
	size, off int // S, O: file read size and offset
	x, y      int // source rect
	sw, sh    int
	cols      int // c, r: display size in cells
	rows      int
	cx, cy    int // X, Y: offset in cell
	z         int32
	stay      bool   // C=1
	virtual   bool   // U=1
	parent    uint32 // P, Q: the image and the placement it is placed relative to
	parentPID uint32
	right     int // H, V: how many cells from it
	down      int
	from, to  int64 // x and y again, for a range of ids
	del       byte  // d=
	work      int64 // image work loading it took (see imageWork)
	used      int   // bytes of its data that the image took (see decodeImage)
}

func parseKitty(ctrl string) *kittyCmd {
	c := &kittyCmd{action: 't', format: 32, medium: 'd'}
	for _, kv := range strings.Split(ctrl, ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || len(k) != 1 {
			continue
		}
		n, _ := strconv.ParseInt(v, 10, 64)
		all := n
		if k[0] != 'i' && k[0] != 'I' && k[0] != 'p' && k[0] != 'P' && k[0] != 'Q' && k[0] != 'z' && k[0] != 'Y' {
			n = max(min(n, maxKittyInt), -maxKittyInt)
		}
		ch := byte(0)
		if len(v) > 0 {
			ch = v[0]
		}
		switch k[0] {
		case 'a':
			c.action = ch
		case 'f':
			c.format = int(n)
		case 't':
			c.medium = ch
		case 'm':
			c.more = n == 1
		case 'q':
			c.quiet = int(n)
		case 'o':
			c.compress = ch
		case 'i':
			c.id = uint32(n)
		case 'I':
			c.num = uint32(n)
		case 'p':
			c.pid = uint32(n)
		case 's':
			c.w = int(n)
		case 'v':
			c.h = int(n)
		case 'S':
			c.size = int(n)
		case 'O':
			c.off = int(n)
		case 'x':
			c.x, c.from = int(n), all
		case 'y':
			c.y, c.to = int(n), all
		case 'w':
			c.sw = int(n)
		case 'h':
			c.sh = int(n)
		case 'c':
			c.cols = int(n)
		case 'r':
			c.rows = int(n)
		case 'X':
			c.cx = int(n)
		case 'Y':
			c.cy = int(n)
		case 'z':
			c.z = int32(n)
		case 'C':
			c.stay = n == 1
		case 'P':
			c.parent = uint32(n)
		case 'Q':
			c.parentPID = uint32(n)
		case 'H':
			c.right = int(n)
		case 'V':
			c.down = int(n)
		case 'U':
			c.virtual = n == 1
		case 'd':
			c.del = ch
		}
	}
	return c
}

// sendsImage reports whether c comes with image data.
func (c *kittyCmd) sendsImage() bool {
	return c.action == 't' || c.action == 'T' || c.action == 'q' || c.action == 'f'
}

// namesFile reports whether the payload names a file or shared memory
// object. It comes whole: m=1 means nothing there, and mpv sends it with
// every frame (#379).
func (c *kittyCmd) namesFile() bool {
	return c.medium == 'f' || c.medium == 't' || c.medium == 's'
}

// cutKitty splits an APC string into a kitty command and its payload. c is
// nil for another string, and for control data over maxKittyCtrl.
func cutKitty(data []byte) (c *kittyCmd, payload []byte) {
	if len(data) == 0 || data[0] != 'G' {
		return nil, nil
	}
	data = data[1:]
	n := bytes.IndexByte(data[:min(len(data), maxKittyCtrl)], ';')
	switch {
	case n >= 0:
		return parseKitty(string(data[:n])), data[n+1:]
	case len(data) <= maxKittyCtrl:
		return parseKitty(string(data)), nil
	}
	return nil, nil
}

// apcDropped answers a kitty command that got too long. An image sent in
// chunks ends with it.
func (s *Screen) apcDropped(head []byte) {
	if len(head) == 0 || head[0] != 'G' || s.noPictures {
		return
	}
	g := &s.gfx
	c := g.pending
	g.pending, g.pendingBuf = nil, nil
	if c == nil {
		c, _ = cutKitty(head)
	}
	if c != nil {
		s.kittyReply(c, errImageTooLarge.Error())
	}
}

// apc handles an APC string; only kitty graphics (starting with G) is known.
func (s *Screen) apc(data []byte) {
	c, payload := cutKitty(data)
	if c == nil || s.noPictures {
		s.unknown()
		return
	}
	g := &s.gfx

	if c.action == 'd' {
		g.pending, g.pendingBuf = nil, nil // a delete ends an unfinished upload (#380)
	}
	if g.pending != nil {
		// Continuation chunk: only m (and q) matter.
		g.addChunk(payload)
		if int64(len(g.pendingBuf)) > s.base64Limit(g.pending) {
			first := g.pending
			g.pending, g.pendingBuf = nil, nil
			s.kittyReply(first, "EFBIG:image too large")
			return
		}
		if c.more {
			return
		}
		c, payload = g.pending, g.pendingBuf
		g.pending, g.pendingBuf = nil, nil
	} else if c.more && c.sendsImage() && !c.namesFile() {
		g.pending = c
		g.pendingBuf, g.marked, g.whole = nil, false, false
		g.addChunk(payload)
		return
	}

	if c.id != 0 && c.num != 0 {
		s.kittyReply(c, "EINVAL:both an image id and a number")
		return
	}
	switch c.action {
	case 't', 'T', 'q':
		s.kittyLoad(c, payload, func(img *Image, err error) { s.kittyShow(c, img, err) })
	case 'p':
		img := s.findImage(c)
		if img == nil {
			s.kittyReply(c, "ENOENT:no such image")
			return
		}
		if err := s.kittyPlace(c, img); err != nil {
			s.kittyReply(c, err.Error())
			return
		}
		s.kittyReply(c, "OK")
	case 'd':
		s.kittyDelete(c)
	case 'f', 'a', 'c':
		var err error
		switch c.action {
		case 'f':
			s.kittyFrame(c, payload)
			return
		case 'a':
			err = s.kittyAnimate(c, time.Now())
		case 'c':
			err = s.kittyCompose(c)
		}
		if err != nil {
			s.kittyReply(c, err.Error())
		}
	default:
		s.unknown()
	}
}

// addChunk adds a part of an image's base64. Parts that are each encoded on
// their own can come without padding: then a "=" marks where one ends, for
// decodeChunks. The base64 of a whole image that is cut anywhere has parts
// that can't be that, and gets no marks.
func (g *graphics) addChunk(payload []byte) {
	g.pendingBuf = append(g.pendingBuf, payload...)
	n := len(payload)
	if n%4 == 0 || g.whole {
		return
	}
	if _, err := base64.RawStdEncoding.Strict().DecodeString(string(payload[n-n%4:])); err == nil { // so it isn't when it ends with "="
		g.pendingBuf, g.marked = append(g.pendingBuf, '='), true
		return
	}
	g.whole = true
	if g.marked {
		g.pendingBuf = slices.DeleteFunc(g.pendingBuf, func(b byte) bool { return b == '=' })
	}
}

// kittyShow finishes a=t, a=T and a=q once the image is decoded, or err says
// why it is not.
func (s *Screen) kittyShow(c *kittyCmd, img *Image, err error) {
	switch {
	case err != nil:
		s.kittyReply(c, err.Error())
		return
	case c.action == 'q':
		s.kittyReply(c, "OK")
		return
	}
	if c.id == 0 {
		// Number-only or anonymous images get an id of our own.
		img.ID = s.gfx.newID()
		if img.own = c.num == 0; img.own && c.action == 't' {
			return // nothing can ever show it
		}
	}
	if !s.addImage(img) {
		s.kittyReply(c, errImageTooLarge.Error())
		return
	}
	if c.action == 'T' {
		if err := s.kittyPlace(c, img); err != nil {
			s.freeUnused(img)
			s.kittyReply(c, err.Error())
			return
		}
	}
	if c.id != 0 || c.num != 0 {
		c.id = img.ID
		s.kittyReply(c, "OK")
	}
}

func (s *Screen) findImage(c *kittyCmd) *Image {
	if c.id != 0 {
		return s.gfx.images[c.id]
	}
	if c.num != 0 { // the newest one
		for im := s.gfx.newest; im != nil; im = im.older {
			if im.Number == c.num {
				return im
			}
		}
	}
	return nil
}

func (s *Screen) kittyReply(c *kittyCmd, msg string) {
	if c.id == 0 && c.num == 0 {
		return
	}
	if c.quiet >= 2 || (c.quiet == 1 && msg == "OK") {
		return
	}
	var b strings.Builder
	b.WriteString("\x1b_G")
	if c.id != 0 {
		fmt.Fprintf(&b, "i=%d", c.id)
	}
	if c.num != 0 {
		if c.id != 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "I=%d", c.num)
	}
	if c.pid != 0 {
		fmt.Fprintf(&b, ",p=%d", c.pid)
	}
	b.WriteByte(';')
	// msg can quote the program's request (a file name in an error), so
	// it goes through send's variable part.
	s.send(b.String(), msg, "\x1b\\")
}

// maxInline is the most data of an image that is decoded at once, as it
// takes no longer than text of that length.
const maxInline = 16 << 10

// kittyLoad decodes the payload of a transmit command into an image, and
// runs then with it, now or later (see besides). The work it takes, for data
// that is no image too, goes on the budget.
func (s *Screen) kittyLoad(c *kittyCmd, payload []byte, then func(*Image, error)) {
	// Pixels sent as they are cost no more than their bytes pay for.
	plain := c.medium == 'd' && c.compress != 'z' && c.format != 100
	if !plain && !s.workLeft() {
		then(nil, errImageBusy)
		return
	}
	l := kittyLoader{
		c: *c, files: !s.noFileMedia, limit: s.imageLimit(), most: s.payloadLimit(),
		reads: s.gfx.reads.counter(), holds: s.wait.onResume == nil,
	}
	finish := func(ok bool) {
		if !ok {
			then(nil, errImageBusy) // l is still being worked on
			return
		}
		s.addWork(l.c.work)
		s.payWork(l.paid)
		then(l.img, l.err)
	}
	if plain && len(payload) <= maxInline {
		l.load(payload)
		finish(true)
		return
	}
	s.besides(func() { l.load(payload) }, finish)
}

// kittyLoader decodes one image. It has nothing of the screen, which goes
// on meanwhile.
type kittyLoader struct {
	c           kittyCmd
	files       bool          // Options.FileMedia
	limit, most int64         // Screen.imageLimit and payloadLimit
	reads       *atomic.Int32 // see inTime
	holds       bool          // Write waits for it

	img  *Image
	err  error
	paid int64 // bytes that count as written
}

func (l *kittyLoader) load(payload []byte) { l.img, l.err = l.decode(payload) }

func (l *kittyLoader) decode(payload []byte) (*Image, error) {
	c := &l.c
	// Decode in place of a copy: a payload can be 85 MiB, or more
	// with a larger image budget.
	raw, err := decodeChunks(payload)
	if err != nil {
		return nil, fmt.Errorf("EINVAL:bad base64")
	}
	// consume removes a temp file or shm object once it proved to be an image.
	consume := func(int) bool { return false }
	switch c.medium {
	case 'd':
		// What looked like the ends of parts can be in the base64 of the
		// whole image by chance (see addChunk). The size tells.
		if n, ok := c.rawSize(l.limit); ok && int64(len(raw)) < n {
			whole := bytes.ReplaceAll(payload, []byte("="), nil)
			if again, err := decodeChunks(whole); err == nil && int64(len(again)) == n {
				raw = again
			}
		}
	case 'f', 't', 's':
		if !l.files {
			return nil, fmt.Errorf("EPERM:file transfer is disabled")
		}
		// Before the file is looked at, so that this tells nothing of it.
		if err := c.checkFormat(l.limit); err != nil {
			return nil, err
		}
		limit := l.most
		if n, ok := c.rawSize(l.limit); ok {
			limit = min(limit, n) // a longer file holds nothing more of it
		}
		raw, consume, err = l.readMedium(string(raw), limit)
		if err != nil {
			return nil, err
		}
		c.work += int64(len(raw))
	default:
		return nil, fmt.Errorf("EINVAL:unsupported medium")
	}
	img, err := decodeImage(c, raw, l.limit)
	if err != nil && c.namesFile() {
		return nil, errMedium
	}
	if err == nil && consume(c.used) {
		// The program made the object for this one image, so its bytes
		// are paid for as if they had been written.
		l.paid = int64(len(raw))
	}
	return img, err
}

// rawSize is how many bytes the image takes as uncompressed pixels, 0 for
// a size that is refused; ok is false for data of another kind.
func (c *kittyCmd) rawSize(limit int64) (n int64, ok bool) {
	if c.compress == 'z' || c.format != 24 && c.format != 32 {
		return 0, false
	}
	if c.w > maxImageSide || c.h > maxImageSide || !fitsLimit(c.w, c.h, 4, limit) {
		return 0, true
	}
	return int64(c.w) * int64(c.h) * int64(c.format/8), true
}

// checkFormat checks what the command itself says of the image.
func (c *kittyCmd) checkFormat(limit int64) error {
	switch c.format {
	case 100:
	case 24, 32:
		if c.w <= 0 || c.h <= 0 || c.w > maxImageSide || c.h > maxImageSide {
			return fmt.Errorf("EINVAL:bad image size")
		}
		if !fitsLimit(c.w, c.h, 4, limit) {
			return errImageTooLarge
		}
	default:
		return fmt.Errorf("EINVAL:unsupported format")
	}
	return nil
}

// decodeImage turns transmitted data into pixels. An image whose pixels,
// as RGBA, would take more than limit bytes is refused before anything
// its size depends on is allocated. It adds the work done to c.work, and
// sets c.used to how many bytes of the data the image took.
func decodeImage(c *kittyCmd, raw []byte, limit int64) (*Image, error) {
	if c.compress == 'z' {
		sent := bytes.NewReader(raw)
		zr, err := zlib.NewReader(sent)
		if err != nil {
			return nil, fmt.Errorf("EINVAL:bad zlib data")
		}
		// Neither format needs more data than this, so a stream that
		// inflates past it is refused, not cut short.
		limit := min(limit, c.dataLimit(limit))
		raw, err = io.ReadAll(io.LimitReader(zr, limit+1))
		c.work += int64(len(raw))
		if err != nil {
			return nil, fmt.Errorf("EINVAL:bad zlib data")
		}
		if int64(len(raw)) > limit {
			return nil, errImageTooLarge
		}
		c.used = int(sent.Size()) - sent.Len()
	}

	if err := c.checkFormat(limit); err != nil {
		return nil, err
	}
	var pix *image.RGBA
	switch c.format {
	case 100:
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("EBADPNG:%v", err)
		}
		// png.Decode first makes an image of the PNG's own type, at
		// most 8 bytes a pixel (16-bit RGBA), so this also keeps that
		// to twice the limit.
		if cfg.Width > maxImageSide || cfg.Height > maxImageSide || !fitsLimit(cfg.Width, cfg.Height, 4, limit) {
			return nil, errImageTooLarge
		}
		// Unpacking a PNG takes four times as long as copying its pixels,
		// and with 16 bits a channel twice that.
		c.work += int64(cfg.Width) * int64(cfg.Height) * 8
		switch cfg.ColorModel {
		case color.Gray16Model, color.RGBA64Model, color.NRGBA64Model:
			c.work += int64(cfg.Width) * int64(cfg.Height) * 8
		}
		r := bytes.NewReader(raw)
		im, err := png.Decode(r)
		if err != nil {
			return nil, fmt.Errorf("EBADPNG:%v", err)
		}
		if c.compress != 'z' {
			c.used = len(raw) - r.Len()
		}
		if p, ok := im.(*image.RGBA); ok && p.Rect.Min == (image.Point{}) {
			pix = p // an opaque PNG in colour: no second copy
			break
		}
		pix = image.NewRGBA(im.Bounds().Sub(im.Bounds().Min))
		draw.Draw(pix, pix.Bounds(), im, im.Bounds().Min, draw.Src)
	case 24, 32:
		bpp := c.format / 8
		if len(raw) < c.w*c.h*bpp {
			return nil, fmt.Errorf("ENODATA:need %d bytes, got %d", c.w*c.h*bpp, len(raw))
		}
		if c.compress != 'z' {
			c.used = c.w * c.h * bpp
		}
		pix = image.NewRGBA(image.Rect(0, 0, c.w, c.h))
		c.work += int64(len(pix.Pix))
		for i, j := 0, 0; i < len(pix.Pix); i, j = i+4, j+bpp {
			r, g, b, a := uint32(raw[j]), uint32(raw[j+1]), uint32(raw[j+2]), uint32(255)
			if bpp == 4 {
				a = uint32(raw[j+3])
			}
			pix.Pix[i] = uint8(r * a / 255)
			pix.Pix[i+1] = uint8(g * a / 255)
			pix.Pix[i+2] = uint8(b * a / 255)
			pix.Pix[i+3] = uint8(a)
		}
	}
	return &Image{ID: c.id, Number: c.num, Pix: pix}, nil
}

// SetFileMedia sets whether programs may have images read from files and
// shared memory (kitty graphics t=f, t=t, t=s). See Options.FileMedia;
// it is off unless the options turned it on.
func (s *Screen) SetFileMedia(allow bool) { s.noFileMedia = !allow }

// shmDir is where shared memory objects (t=s) live. Tests point it at a
// directory of their own.
var shmDir = "/dev/shm"

// errMedium answers for everything that can go wrong with a named file or
// object once it is looked at, bad image data too. The reply goes to the
// program, which may run on another machine: different errors would tell it
// which files exist here and how large they are (#379).
var errMedium = errors.New("EBADF:failed to read image file")

// readMedium reads image data from a file, temp file or shared memory
// object named in the payload. Program output chooses the name, so it must
// never touch anything but a regular file. It can block all the same, on a
// network mount whose server is gone: see kittyLoader.readMedium. consume
// removes a temp file or shm object; the caller runs it once the data has
// decoded as an image, with how many bytes of it that took, so output can't
// be used to delete other programs' files. No more than limit bytes are read
// as data.
//
// consume reports whether it removed the object: only then can the program
// not have it read again and again.
//
// Any error from looking at the file is errMedium.
func readMedium(c *kittyCmd, name string, limit int64) (data []byte, consume func(used int) bool, err error) {
	if !fileMedium {
		// Before anything looks at the path: on Windows \\server\share
		// would make the system sign in to a server of the output's
		// choice, with the user's name and password hash (#291).
		return nil, nil, fmt.Errorf("ENOTSUP:file transmission is not supported on this system")
	}
	path := name
	if c.medium == 's' {
		// The kitty specification has programs write "/NAME", as for
		// shm_open, and terminals take it without the slash too.
		name = strings.TrimPrefix(name, "/")
		// glibc keeps named semaphores there too, as sem.NAME.
		if name == "" || name == "." || name == ".." || strings.Contains(name, "/") || strings.HasPrefix(name, "sem.") {
			return nil, nil, fmt.Errorf("EINVAL:bad shared memory name")
		}
		path = filepath.Join(shmDir, name)
		// shm_open opens with O_NOFOLLOW: a symbolic link in the shared
		// memory directory (anyone may make one there) is not an object
		// (#374).
		if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return nil, nil, errMedium
		}
	}
	shmName := path
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return nil, nil, fmt.Errorf("EINVAL:not an absolute path")
	}
	// Check where the path really leads, so a symlink can't smuggle in a
	// device or a /proc file.
	path, err = resolveMedium(path)
	if err != nil {
		return nil, nil, errMedium
	}
	if !mediumPathAllowed(path) {
		return nil, nil, errMedium
	}
	f, err := openMedium(path)
	if err != nil {
		return nil, nil, errMedium
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, errMedium
	}
	if !st.Mode().IsRegular() {
		return nil, nil, errMedium
	}
	if c.off > 0 {
		if _, err := f.Seek(int64(c.off), io.SeekStart); err != nil {
			return nil, nil, errMedium
		}
	}
	if c.size > 0 {
		limit = min(limit, int64(c.size))
	}
	// All of it at once: growing a buffer copies a large file several times.
	data = make([]byte, max(min(limit, st.Size()-int64(c.off)), 0))
	n, err := io.ReadFull(f, data)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, nil, errMedium
	}
	data = data[:n]
	consume = func(int) bool { return false }
	switch c.medium {
	case 's':
		// Nearly any object holds the pixels of some small picture, so it
		// must also have the size of this one (#358). One that stays is not
		// paid for: a program that sends many gets EBUSY after a while.
		page := int64(os.Getpagesize())
		rest := st.Size() - int64(len(data))
		if c.off != 0 || !ownFile(st) || rest < 0 || rest >= page {
			break
		}
		tail := make([]byte, rest)
		if _, err := io.ReadFull(f, tail); err != nil {
			break
		}
		// Remove the name in the shared memory directory, as shm_unlink
		// does, never what it resolved to (#374).
		consume = func(used int) bool {
			fits := int64(used) == st.Size() || st.Size()%page == 0 && st.Size()-int64(used) < page &&
				allZero(data[used:]) && allZero(tail)
			if !fits {
				return false
			}
			// Decoding took a while: the name must still be this object's.
			now, err := os.Lstat(shmName)
			return err == nil && os.SameFile(now, st) && os.Remove(shmName) == nil
		}
	case 't':
		// Only delete temp files that look like they were made for this
		// protocol, as the kitty specification requires.
		if strings.Contains(path, "tty-graphics-protocol") && inTempDir(path) {
			consume = func(int) bool { return os.Remove(path) == nil }
		}
	}
	return data, consume, nil
}

func allZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// inTempDir reports whether a resolved path is in a temporary directory.
func inTempDir(path string) bool {
	dirs := []string{"/tmp", "/dev/shm"}
	if d, err := filepath.EvalSymlinks(os.TempDir()); err == nil {
		dirs = append(dirs, d)
	}
	for _, d := range dirs {
		if strings.HasPrefix(path, d+"/") {
			return true
		}
	}
	return false
}

// mediumPathAllowed reports whether a resolved path may be read as image
// data. Kernel interfaces and devices are out: they can block, never end,
// or have side effects when read.
func mediumPathAllowed(path string) bool {
	under := func(dir string) bool { return path == dir || strings.HasPrefix(path, dir+"/") }
	if under("/dev/shm") {
		return true
	}
	return !under("/proc") && !under("/sys") && !under("/dev")
}

func (s *Screen) kittyPlace(c *kittyCmd, img *Image) error {
	if c.virtual && c.parent != 0 {
		return errVirtual
	}
	b := img.Pix.Bounds()
	src := image.Rect(c.x, c.y, c.x+c.sw, c.y+c.sh)
	if c.sw <= 0 {
		src.Max.X = b.Max.X
	}
	if c.sh <= 0 {
		src.Max.Y = b.Max.Y
	}
	src = src.Intersect(b)
	if src.Empty() {
		return fmt.Errorf("EINVAL:empty source rectangle")
	}
	if c.cols > maxPlaceCells || c.rows > maxPlaceCells {
		return fmt.Errorf("EINVAL:placement too large")
	}
	cw, ch := s.cellW, s.cellH
	// X and Y are offsets inside the first cell.
	c.cx, c.cy = min(max(c.cx, 0), cw-1), min(max(c.cy, 0), ch-1)
	p := &Placement{Image: img, ID: c.pid, Src: src, X: c.cx, Y: c.cy, Z: c.z, Cols: c.cols, Rows: c.rows}
	switch {
	case c.cols > 0 && c.rows > 0:
		p.W, p.H = c.cols*cw-c.cx, c.rows*ch-c.cy
		p.grid = true
	case c.cols > 0:
		p.W = c.cols*cw - c.cx
		p.H = mulDiv(src.Dy(), p.W, src.Dx())
	case c.rows > 0:
		p.H = c.rows*ch - c.cy
		p.W = mulDiv(src.Dx(), p.H, src.Dy())
	}
	if p.W > 0 && p.H > 0 {
		p.Cols = (c.cx + p.W + cw - 1) / cw
		p.Rows = (c.cy + p.H + ch - 1) / ch
	}
	if p.Cols > maxPlaceCells || p.Rows > maxPlaceCells {
		return fmt.Errorf("EINVAL:placement too large")
	}
	if c.virtual {
		s.placeVirtual(p, c.cols, c.rows)
		return nil
	}
	if c.parent != 0 {
		s.setSize(p)
		return s.placeRelative(p, c)
	}
	if !s.place(p, c.stay) {
		return errImageBusy
	}
	return nil
}

func (s *Screen) kittyDelete(c *kittyCmd) {
	free := c.del >= 'A' && c.del <= 'Z' // upper case also frees the image data
	d := c.del | 0x20
	if c.del == 0 {
		d = 'a'
	}
	alt := s.modes.AltScreen
	base := s.hist.total
	onScreen := func(p *Placement) bool { return p.alt == alt && p.line+int64(p.Rows) > base && p.hasPlace() }
	covers := func(p *Placement, col, row int) bool {
		r := int(p.line - base)
		return col >= p.Col && col < p.Col+p.Cols && row >= r && row < r+p.Rows
	}
	var del func(*Placement) bool
	virtual := false // del is for virtual ones too
	switch d {
	case 'a':
		del = onScreen
	case 'i', 'n':
		img := s.findImage(c)
		if img == nil {
			return
		}
		if free && c.pid == 0 {
			s.deleteImage(img)
			return
		}
		del = func(p *Placement) bool { return p.Image == img && (c.pid == 0 || p.ID == c.pid) }
		virtual = true
	case 'c':
		del = func(p *Placement) bool { return onScreen(p) && covers(p, s.cur.x, s.cur.y) }
	case 'p':
		del = func(p *Placement) bool { return onScreen(p) && covers(p, c.x-1, c.y-1) }
	case 'q':
		del = func(p *Placement) bool { return onScreen(p) && covers(p, c.x-1, c.y-1) && p.Z == c.z }
	case 'x':
		del = func(p *Placement) bool { return onScreen(p) && c.x-1 >= p.Col && c.x-1 < p.Col+p.Cols }
	case 'y':
		del = func(p *Placement) bool {
			r := int(p.line - base)
			return onScreen(p) && c.y-1 >= r && c.y-1 < r+p.Rows
		}
	case 'z':
		del = func(p *Placement) bool { return onScreen(p) && p.Z == c.z }
	case 'r': // images by a range of ids
		in := func(img *Image) bool { return !img.own && int64(img.ID) >= c.from && int64(img.ID) <= c.to }
		if free {
			for im := s.gfx.oldest; im != nil; {
				next := im.newer
				if in(im) {
					s.deleteImage(im)
				}
				im = next
			}
			return
		}
		del = func(p *Placement) bool { return in(p.Image) }
		virtual = true
	case 'f': // the animation frames, not the placements
		if img := s.findImage(c); img != nil {
			s.deleteFrames(img)
		}
		return
	default:
		return
	}
	s.settleForDelete()
	var hit []*Image
	s.deleteAnyPlacement(func(p *Placement) bool {
		if del(p) {
			hit = append(hit, p.Image)
			return true
		}
		return false
	})
	if virtual { // after those relative to them that del is for as well
		s.deleteVirtual(del)
	}
	if free {
		for _, img := range hit {
			if img.placed == 0 {
				s.deleteImage(img)
			}
		}
	}
	s.markAllDirty()
}

// decodeChunks decodes base64 that is joined from the chunks of an image.
// Most programs cut up the base64 of the whole image, but some (chafa) encode
// each chunk on its own, with padding at its end (or see addChunk).
func decodeChunks(b64 []byte) ([]byte, error) {
	raw := make([]byte, base64.RawStdEncoding.DecodedLen(len(b64)))
	n := 0
	for len(b64) > 0 {
		chunk, rest, _ := bytes.Cut(b64, []byte("="))
		m, err := base64.RawStdEncoding.Decode(raw[n:], chunk)
		if err != nil {
			return nil, err
		}
		n, b64 = n+m, bytes.TrimLeft(rest, "=")
	}
	return raw[:n], nil
}
