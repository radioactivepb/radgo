package vt

import (
	"slices"
	"unicode/utf8"
)

// markIndex maps a placeholder mark to its number.
var markIndex = func() map[rune]int {
	m := make(map[rune]int, len(placeholderMarks))
	for i, r := range placeholderMarks {
		m[r] = i
	}
	return m
}()

// PlaceholderView is a cell showing part of a virtual placement: the piece
// at row PR, column PC of the placement's grid of cells.
type PlaceholderView struct {
	Col    int
	P      *Placement
	PR, PC int
}

// placeholderCell is what one placeholder cell says.
type placeholderCell struct {
	img, pid   uint32
	row, col   int
	msb        int
	nrow, ncol bool // whether the marks gave the row and column
	nmsb       bool // and the top byte
}

// decodePlaceholder reads a cell; ok is false for anything but U+10EEEE.
func (s *Screen) decodePlaceholder(c Cell) (pc placeholderCell, ok bool) {
	if s.Base(c.Rune) != PlaceholderRune {
		return pc, false
	}
	pc.img = colorID(c.Style.FG)
	if ul, ok := s.UnderlineColor(c.Style); ok {
		pc.pid = colorID(ul)
	}
	if IsCluster(c.Rune) {
		text := s.ClusterText(c.Rune)
		_, n := utf8.DecodeRuneInString(text)
		text = text[n:]
		for i := 0; i < 3 && text != ""; i++ {
			r, n := utf8.DecodeRuneInString(text)
			text = text[n:]
			v, ok := markIndex[r]
			if !ok {
				break
			}
			switch i {
			case 0:
				pc.row, pc.nrow = v, true
			case 1:
				pc.col, pc.ncol = v, true
			case 2:
				pc.msb, pc.nmsb = v, true
			}
		}
	}
	return pc, true
}

// colorID is the number a placeholder's colour stands for: a true colour's
// 24 bits or a palette index.
func colorID(c Color) uint32 {
	if r, g, b, ok := c.RGB(); ok {
		return uint32(r)<<16 | uint32(g)<<8 | uint32(b)
	}
	if i, ok := c.Index(); ok {
		return uint32(i)
	}
	return 0
}

// Placeholders returns the placeholder cells of a row (as ViewLine gives
// it) that show a virtual placement. What it returns belongs to the Screen, as
// with Images.
func (s *Screen) Placeholders(line []Cell) []PlaceholderView {
	if len(s.gfx.virtual) == 0 {
		return nil
	}
	var out []PlaceholderView
	var prev placeholderCell
	havePrev := false
	for x, c := range line {
		pc, ok := s.decodePlaceholder(c)
		if !ok {
			havePrev = false
			continue
		}
		// What the marks leave out continues the cell before, when that
		// is part of the same image and row.
		if havePrev && pc.img == prev.img && pc.pid == prev.pid {
			switch {
			case !pc.nrow:
				pc.row, pc.col, pc.msb = prev.row, prev.col+1, prev.msb
			case !pc.ncol && pc.row == prev.row:
				pc.col, pc.msb = prev.col+1, prev.msb
			case !pc.nmsb && pc.row == prev.row && pc.col == prev.col+1:
				pc.msb = prev.msb
			}
		}
		prev, havePrev = pc, true
		id := pc.img | uint32(pc.msb)<<24
		p := s.findVirtual(id, pc.pid)
		if p == nil || pc.row >= p.Rows || pc.col >= p.Cols {
			continue
		}
		out = append(out, PlaceholderView{Col: x, P: p, PR: pc.row, PC: pc.col})
	}
	return out
}

// findVirtual returns the virtual placement of image id with placement id
// pid, or with pid 0 the most recent one of the image.
func (s *Screen) findVirtual(id, pid uint32) *Placement {
	g := &s.gfx
	if g.byID == nil {
		g.byID = make(map[virtualKey]*Placement, 2*len(g.virtual))
		for _, p := range g.virtual { // the most recent one is last
			g.byID[virtualKey{p.Image.ID, p.ID}] = p
			g.byID[virtualKey{p.Image.ID, 0}] = p
		}
	}
	return g.byID[virtualKey{id, pid}]
}

type virtualKey struct{ img, pid uint32 }

// placeVirtual keeps p to be shown by placeholders, in a grid of cols by
// rows cells (worked out from the image's size when not given).
func (s *Screen) placeVirtual(p *Placement, cols, rows int) {
	w, h := p.Src.Dx(), p.Src.Dy()
	switch {
	case cols > 0 && rows > 0:
		p.Cols, p.Rows = cols, rows
	case cols > 0:
		p.Cols = cols
		p.Rows = max((mulDiv(cols*s.cellW, h, w)+s.cellH-1)/s.cellH, 1)
	case rows > 0:
		p.Rows = rows
		p.Cols = max((mulDiv(rows*s.cellH, w, h)+s.cellW-1)/s.cellW, 1)
	default:
		p.Cols = (w + s.cellW - 1) / s.cellW
		p.Rows = (h + s.cellH - 1) / s.cellH
	}
	p.Cols, p.Rows = min(p.Cols, len(placeholderMarks)), min(p.Rows, len(placeholderMarks))
	p.X, p.Y, p.W, p.H = 0, 0, 0, 0 // the renderer fits the image to the grid
	g := &s.gfx
	p.virtual = true
	p.Image.virtual++ // before the old one goes, so the image stays
	s.deleteVirtual(func(q *Placement) bool {
		if q.Image != p.Image || q.ID != p.ID {
			return false
		}
		p.order = q.order
		s.handOver(q, p)
		return true
	})
	if p.order == 0 {
		g.order++
		p.order = g.order
	}
	g.virtual, g.byID = append(g.virtual, p), nil
	if len(g.virtual) > maxPlacements {
		first := g.virtual[0]
		s.deleteVirtual(func(q *Placement) bool { return q == first })
	}
	s.markAllDirty()
}

func (s *Screen) deleteVirtual(del func(*Placement) bool) {
	g := &s.gfx
	n := len(g.virtual)
	g.virtual = slices.DeleteFunc(g.virtual, func(p *Placement) bool {
		if !del(p) {
			return false
		}
		p.gone = true
		p.Image.virtual--
		s.freeUnused(p.Image)
		return true
	})
	if len(g.virtual) != n {
		g.byID = nil
		s.dropOrphans()
		s.markAllDirty()
	}
}

// FitPlaceholder returns the size and offset, in pixels, at which a virtual
// placement's image is drawn in its grid of cells of cw by ch pixels: as
// big as fits with its shape kept, centred.
func FitPlaceholder(p *Placement, cw, ch int) (w, h, x, y int) {
	bw, bh := p.Cols*cw, p.Rows*ch
	sw, sh := p.Src.Dx(), p.Src.Dy()
	if sw <= 0 || sh <= 0 {
		return 0, 0, 0, 0
	}
	w, h = bw, mulDiv(sh, bw, sw)
	if h > bh {
		w, h = mulDiv(sw, bh, sh), bh
	}
	return w, h, (bw - w) / 2, (bh - h) / 2
}
