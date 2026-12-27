package vt

import (
	"errors"
	"slices"
)

// Relative placements (kitty graphics P=, Q=, H=, V=): shown some cells from
// another placement, their parent. They are in a list of their own, apart from
// graphics.placements, and where they are is worked out from the parent each time it
// is needed (see locate). So what moves a placement, such as scrolling and reflow,
// need not know of them.

// maxRelative is how many placements can hang on each other, the first parent
// not counted. The kitty specification asks for 8, and kitty has it too.
const maxRelative = 8

// relation is what a placement knows about those it hangs on.
type relation struct {
	parent *Placement // nil for one that is not relative
	// The cells from the parent's top left to this one's.
	dx, dy int
	// cutTop is how many rows of cells were cut off at the top. The
	// placements relative to this one still count from there.
	cutTop  int
	virtual bool // see graphics.virtual
	gone    bool // it is deleted, and so are those relative to it
	coming  bool // it has no line yet: see show
	// shown says that the placement has a place, which is at, as of the last
	// settleRelative. line and Col can be those of a later locate.
	shown bool
	at    Pos
	hit   bool // for shiftPlacements and clearImages
}

var (
	errNoParent    = errors.New("ENOPARENT:the parent image has no such placement")
	errNoParentImg = errors.New("ENOPARENT:no such parent image")
	errOwnParent   = errors.New("EINVAL:a placement can't be its own parent")
	errCycle       = errors.New("ECYCLE:the parent is itself relative to this placement")
	errTooDeep     = errors.New("ETOODEEP:too many placements relative to each other")
	errVirtual     = errors.New("EINVAL:a virtual placement can't have a parent")
)

// root returns the placement that p hangs on in the end, which is p itself if
// it is not relative.
func (p *Placement) root() *Placement {
	for p.parent != nil {
		p = p.parent
	}
	return p
}

// hangsOn reports how many steps p is below q, or -1 if it does not hang on it.
func (p *Placement) hangsOn(q *Placement) int {
	for n := 0; p != nil; n, p = n+1, p.parent {
		if p == q {
			return n
		}
	}
	return -1
}

// findParent returns the placement a command names as a parent: placement pid of
// image id, or with pid 0 the first of the image. Those of the other screen are
// not there for the program, as in kitty.
func (s *Screen) findParent(id, pid uint32) (*Placement, error) {
	img := s.gfx.images[id]
	if img == nil {
		return nil, errNoParentImg
	}
	var found *Placement
	look := func(list []*Placement) {
		for _, p := range list {
			if p.Image != img || pid != 0 && p.ID != pid || found != nil && found.order < p.order {
				continue
			}
			if r := p.root(); r.virtual || r.alt == s.modes.AltScreen {
				found = p
			}
		}
	}
	look(s.gfx.placements)
	look(s.gfx.virtual)
	look(s.gfx.relative)
	if found == nil {
		return nil, errNoParent
	}
	return found, nil
}

// placeRelative shows p, which has its size, relative to the placement that c
// names. The cursor stays where it is.
func (s *Screen) placeRelative(p *Placement, c *kittyCmd) error {
	s.repaintSettle()
	parent, err := s.findParent(c.parent, c.parentPID)
	if err != nil {
		return err
	}
	if p.ID != 0 && parent.Image == p.Image && parent.ID == p.ID {
		return errOwnParent
	}
	depth := parent.hangsOn(parent.root()) + 1
	if old := s.findPlacement(p.Image, p.ID); old != nil {
		if parent.hangsOn(old) >= 0 {
			return errCycle
		}
		// Those relative to the old one come along.
		below := 0
		for _, q := range s.gfx.relative {
			below = max(below, q.hangsOn(old))
		}
		depth += below
	}
	if depth > maxRelative {
		return errTooDeep
	}
	p.parent, p.dx, p.dy = parent, c.right, c.down
	p.wasNow(s.cellW, s.cellH)
	s.replace(p)
	s.addRelative(p)
	return nil
}

// findPlacement returns the placement of img with an id, which is not 0, unless
// it is a virtual one.
func (s *Screen) findPlacement(img *Image, id uint32) *Placement {
	if id == 0 || img.placed == 0 {
		return nil
	}
	is := func(p *Placement) bool { return p.Image == img && p.ID == id }
	for _, list := range [][]*Placement{s.gfx.placements, s.gfx.relative} {
		if i := slices.IndexFunc(list, is); i >= 0 {
			return list[i]
		}
	}
	return nil
}

// replace takes away the placement that p, of the same image and with the same
// id, is to be shown for. p gets its order and those that are relative to it.
func (s *Screen) replace(p *Placement) {
	for {
		old := s.findPlacement(p.Image, p.ID)
		if old == nil {
			return
		}
		p.order = old.order
		s.handOver(old, p)
		is := func(q *Placement) bool { return q == old }
		s.markPlaced(is)
		p.Image.placed++ // the image stays when its last placement goes
		s.deleteAnyPlacement(is)
		p.Image.placed--
	}
}

// handOver makes the placements relative to old relative to p.
func (s *Screen) handOver(old, p *Placement) {
	for _, q := range s.gfx.relative {
		if q.parent == old {
			q.parent = p
		}
	}
}

// addRelative keeps p, whose parent is known. Past maxPlacements the oldest
// relative one goes.
func (s *Screen) addRelative(p *Placement) {
	g := &s.gfx
	if p.order == 0 {
		g.order++
		p.order = g.order
	}
	p.gone, p.shown = false, false
	p.Image.placed++
	p.Image.alt = s.modes.AltScreen
	g.relative = append(g.relative, p)
	if len(g.relative) > maxPlacements {
		first := g.relative[0]
		s.deleteRelative(func(q *Placement) bool { return q == first })
	}
}

// deleteAnyPlacement is deletePlacements for the relative ones too.
func (s *Screen) deleteAnyPlacement(del func(*Placement) bool) {
	s.deleteRelative(del)
	s.deletePlacements(del)
}

// deleteRelative removes the relative placements del reports true for, and those
// relative to them.
func (s *Screen) deleteRelative(del func(*Placement) bool) {
	g := &s.gfx
	n := len(g.relative)
	if g.relative = s.without(g.relative, del); len(g.relative) < n {
		s.dropOrphans()
	}
}

// without removes from list, which is graphics.placements or
// graphics.relative, the placements del reports true for. It is asked once for
// each. An image nobody can show again goes with its last placement.
func (s *Screen) without(list []*Placement, del func(*Placement) bool) []*Placement {
	return slices.DeleteFunc(list, func(p *Placement) bool {
		if !del(p) {
			return false
		}
		p.gone = true
		if p.shown {
			s.markRows(p.at.Line, p.Rows)
		}
		p.Image.placed--
		s.freeUnused(p.Image)
		return true
	})
}

// dropOrphans removes the relative placements whose parent is gone, or the
// parent's parent. An image that nothing shows any more then goes too, also one a
// program knows by an id: the kitty specification has it so.
func (s *Screen) dropOrphans() {
	g := &s.gfx
	if len(g.relative) == 0 {
		return
	}
	var images []*Image
	g.relative = s.without(g.relative, func(p *Placement) bool {
		for q := p.parent; q != nil; q = q.parent {
			if q.gone {
				images = append(images, p.Image)
				return true
			}
		}
		return false
	})
	for _, img := range images {
		// A repaint that Windows sends is not the program's doing.
		if img.placed == 0 && img.virtual == 0 && !s.rep.in && g.images[img.ID] == img {
			g.forgetImage(img)
			img.cleared = true
		}
	}
}

// locate works out where the relative placements are in a view scrolled back by
// offset, and calls each with every one of them and whether it has a place:
// one that hangs on a virtual placement has none unless placeholders show that.
func (s *Screen) locate(offset int, each func(p *Placement, ok bool)) {
	var at map[*Placement]Pos
	for _, p := range s.gfx.relative {
		root := p.root()
		if !root.virtual {
			each(p, p.follow(Pos{root.line, root.Col}, root.alt))
			continue
		}
		if at == nil {
			at = s.placeholderOrigins(offset)
		}
		from, ok := at[root]
		each(p, ok && p.follow(from, s.modes.AltScreen))
	}
}

// locateReal is locate for those that do not hang on a virtual placement and are
// on the screen shown, which each is called with.
func (s *Screen) locateReal(each func(p *Placement)) {
	for _, p := range s.gfx.relative {
		root := p.root()
		if !root.virtual && !root.coming && root.alt == s.modes.AltScreen && p.follow(Pos{root.line, root.Col}, root.alt) {
			each(p)
		}
	}
}

// follow gives p its place, with that of its root. It reports false if it is so
// far away that it can't be in view: front ends multiply columns by the size of a
// cell.
func (p *Placement) follow(root Pos, alt bool) bool {
	dx, dy := int64(p.dx), int64(p.dy)
	for q := p.parent; q != nil; q = q.parent {
		dx, dy = dx+int64(q.dx), dy+int64(q.dy-q.cutTop)
	}
	col := int64(root.Col) + dx
	if max(col, -col, dy, -dy) >= maxKittyInt/maxCellPixels {
		return false
	}
	p.line, p.Col, p.alt = root.Line+dy, int(col), alt
	return true
}

// placeholderOrigins returns where the virtual placements are that relative
// ones hang on: where their first column and first row would be, going by the
// placeholders in view. If one is there several times it is the leftmost column
// and the topmost row, as the kitty specification has it.
func (s *Screen) placeholderOrigins(offset int) map[*Placement]Pos {
	at := map[*Placement]Pos{}
	first := s.ViewToPos(0, 0, offset).Line
	for y := range s.rows {
		for _, v := range s.Placeholders(s.ViewLine(y, offset)) {
			o := Pos{first + int64(y-v.PR), v.Col - v.PC}
			if was, ok := at[v.P]; ok {
				o = Pos{min(o.Line, was.Line), min(o.Col, was.Col)}
			}
			at[v.P] = o
		}
	}
	return at
}

// settleRelative brings what is known of the places of the relative placements
// up to date with the screen, and marks the rows where one came or went.
func (s *Screen) settleRelative() {
	if len(s.gfx.relative) == 0 {
		return
	}
	s.locate(0, func(p *Placement, ok bool) {
		now := Pos{p.line, p.Col}
		if ok == p.shown && (!ok || now == p.at) {
			return
		}
		if p.shown {
			s.markRows(p.at.Line, p.Rows)
		}
		if ok {
			s.markRows(now.Line, p.Rows)
		}
		p.shown, p.at = ok, now
	})
}

// markRows marks n rows from a line on, as far as they are on the screen.
func (s *Screen) markRows(line int64, n int) {
	top := line - s.hist.total
	for y := max(top, 0); y < min(top+int64(n), int64(s.rows)); y++ {
		s.dirty[y] = true
	}
}

// hasPlace reports whether line and Col say where p is on the screen.
func (p *Placement) hasPlace() bool { return p.parent == nil || p.shown }

// scanWork is the work of looking at a cell for a placeholder.
const scanWork = 8

// settleForDelete is settleRelative for a command that deletes by place. Past the
// work budget, where many of them come at once, the places of before must do.
func (s *Screen) settleForDelete() {
	onVirtual := func(p *Placement) bool { return p.root().virtual }
	if slices.ContainsFunc(s.gfx.relative, onVirtual) && !s.chargeWork(int64(s.rows)*int64(s.cols)*scanWork) {
		return
	}
	s.settleRelative()
}
