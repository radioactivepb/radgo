package sqlite

import (
	"encoding/binary"
	"errors"
	"sort"
)

const (
	typeIndexInterior = 2
	typeTableInterior = 5
	typeIndexLeaf     = 10
	typeTableLeaf     = 13

	maxDepth = 64
)

var errStop = errors.New("stop")

// bpage is a parsed B-tree page.
type bpage struct {
	data   []byte
	typ    byte
	ncell  int
	cells  int // offset of the cell pointer array
	hdrEnd int // end of the page header, where cells may start
	right  uint32
}

func (p *bpage) interior() bool { return p.typ == typeIndexInterior || p.typ == typeTableInterior }
func (p *bpage) isIndex() bool  { return p.typ == typeIndexInterior || p.typ == typeIndexLeaf }

func (db *DB) btreePage(n uint32) (*bpage, error) {
	d, err := db.rawPage(n)
	if err != nil {
		return nil, err
	}
	off := 0
	if n == 1 {
		off = 100
	}
	if len(d) < off+8 {
		return nil, corrupt("page %d is truncated", n)
	}
	p := &bpage{data: d[:db.usable], typ: d[off]}
	switch p.typ {
	case typeIndexInterior, typeTableInterior:
		p.cells = off + 12
		if len(d) < p.cells {
			return nil, corrupt("page %d is truncated", n)
		}
		p.right = binary.BigEndian.Uint32(d[off+8:])
	case typeIndexLeaf, typeTableLeaf:
		p.cells = off + 8
	default:
		return nil, corrupt("page %d is not a B-tree page (type %d)", n, p.typ)
	}
	p.hdrEnd = p.cells
	p.ncell = int(binary.BigEndian.Uint16(d[off+3:]))
	if p.cells+2*p.ncell > db.usable {
		return nil, corrupt("page %d: cell pointer array overflows the page", n)
	}
	return p, nil
}

// cellOff returns the offset of cell i.
func (db *DB) cellOff(p *bpage, i int) (int, error) {
	o := int(binary.BigEndian.Uint16(p.data[p.cells+2*i:]))
	if o < p.hdrEnd+2*p.ncell || o >= db.usable {
		return 0, corrupt("cell offset %d is outside the page", o)
	}
	return o, nil
}

// cell is a decoded cell.
type cell struct {
	left    uint32 // interior cells
	rowid   int64  // table cells: the rowid, or the key of an interior cell
	payload []byte // leaf table cells and index cells
}

// localSize returns how many of the P payload bytes stay on the page.
func (db *DB) localSize(p *bpage, total uint64) int {
	u := db.usable
	var x int
	if p.typ == typeTableLeaf {
		x = u - 35
	} else {
		x = (u-12)*64/255 - 23
	}
	if total <= uint64(x) {
		return int(total)
	}
	m := (u-12)*32/255 - 23
	k := m + int((total-uint64(m))%uint64(u-4))
	if k <= x {
		return k
	}
	return m
}

func (db *DB) readCell(p *bpage, i int, withPayload bool) (cell, error) {
	return db.readCellSeen(p, i, withPayload, nil)
}

// readCellSeen is readCell that records the overflow pages it reads in
// seen (a scan's set of visited pages, so that a page shared by two
// cells is an error rather than read again; #249), or in a set of its
// own when seen is nil.
func (db *DB) readCellSeen(p *bpage, i int, withPayload bool, seen map[uint32]struct{}) (cell, error) {
	o, err := db.cellOff(p, i)
	if err != nil {
		return cell{}, err
	}
	d := p.data
	var c cell
	if p.interior() {
		if o+4 > len(d) {
			return c, corrupt("cell is cut off by the page end")
		}
		c.left = binary.BigEndian.Uint32(d[o:])
		o += 4
		if p.typ == typeTableInterior {
			k, n := varint(d[o:])
			if n == 0 {
				return c, corrupt("cell is cut off by the page end")
			}
			c.rowid = int64(k)
			return c, nil
		}
	}
	size, n := varint(d[o:])
	if n == 0 {
		return c, corrupt("cell is cut off by the page end")
	}
	o += n
	if p.typ == typeTableLeaf {
		k, n := varint(d[o:])
		if n == 0 {
			return c, corrupt("cell is cut off by the page end")
		}
		c.rowid = int64(k)
		o += n
	}
	if !withPayload {
		return c, nil
	}
	if size > uint64(db.info.PageCount)*uint64(db.info.PageSize) {
		return c, corrupt("payload of %d bytes is larger than the database", size)
	}
	local := db.localSize(p, size)
	if o+local > len(d) || (uint64(local) < size && o+local+4 > len(d)) {
		return c, corrupt("cell payload is cut off by the page end")
	}
	if uint64(local) == size {
		c.payload = d[o : o+local]
		return c, nil
	}
	buf := make([]byte, 0, min(size, uint64(db.usable)*4))
	buf = append(buf, d[o:o+local]...)
	next := binary.BigEndian.Uint32(d[o+local:])
	hops := 0
	if seen == nil {
		seen = map[uint32]struct{}{}
	}
	for uint64(len(buf)) < size {
		if next == 0 {
			return c, corrupt("overflow chain ends early")
		}
		hops++
		if _, dup := seen[next]; dup || hops > db.info.PageCount {
			return c, corrupt("overflow chain loops or is shared")
		}
		seen[next] = struct{}{}
		op, err := db.rawPage(next)
		if err != nil {
			return c, err
		}
		next = binary.BigEndian.Uint32(op)
		chunk := op[4:db.usable]
		if rest := size - uint64(len(buf)); uint64(len(chunk)) > rest {
			chunk = chunk[:rest]
		}
		buf = append(buf, chunk...)
	}
	c.payload = buf
	return c, nil
}

// walker visits every cell of one B-tree once, in key order.
type walker struct {
	db      *DB
	visited map[uint32]struct{}
}

func (db *DB) newWalker() *walker { return &walker{db: db, visited: map[uint32]struct{}{}} }

// walk calls fn for each leaf cell of a table tree (rowid, payload) or each
// entry of an index tree (payload, including interior cells).
func (w *walker) walk(n uint32, depth int, wantTable bool, fn func(c cell) error) error {
	if depth > maxDepth {
		return corrupt("B-tree is deeper than %d levels", maxDepth)
	}
	if _, dup := w.visited[n]; dup {
		return corrupt("page %d is reachable twice in one B-tree", n)
	}
	w.visited[n] = struct{}{}
	p, err := w.db.btreePage(n)
	if err != nil {
		return err
	}
	if p.isIndex() == wantTable {
		return corrupt("page %d has the wrong B-tree type", n)
	}
	if err := w.db.checkCells(p, n); err != nil {
		return err
	}
	for i := 0; i < p.ncell; i++ {
		if p.interior() {
			c, err := w.db.readCellSeen(p, i, !wantTable, w.visited)
			if err != nil {
				return err
			}
			if err := w.walk(c.left, depth+1, wantTable, fn); err != nil {
				return err
			}
			if !wantTable {
				if err := fn(c); err != nil {
					return err
				}
			}
			continue
		}
		c, err := w.db.readCellSeen(p, i, true, w.visited)
		if err != nil {
			return err
		}
		if err := fn(c); err != nil {
			return err
		}
	}
	if p.interior() {
		return w.walk(p.right, depth+1, wantTable, fn)
	}
	return nil
}

// checkCells reports an error when two cells of page n overlap, as they
// never do in a valid file: cell pointers that all point at one large
// cell made a scan decode it once per pointer (#249).
func (db *DB) checkCells(p *bpage, n uint32) error {
	spans := make([][2]int, p.ncell)
	d := p.data
	for i := range spans {
		o, err := db.cellOff(p, i)
		if err != nil {
			return err
		}
		e := o
		if p.interior() {
			e += 4
		}
		if p.typ == typeTableInterior {
			_, k := varint(d[min(e, len(d)):])
			e += k
		} else {
			size, k := varint(d[min(e, len(d)):])
			e += k
			if k > 0 && p.typ == typeTableLeaf {
				_, k = varint(d[min(e, len(d)):])
				e += k
			}
			if k > 0 {
				local := db.localSize(p, size)
				e += local
				if uint64(local) < size {
					e += 4
				}
			}
		}
		spans[i] = [2]int{o, e}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	for i := 1; i < len(spans); i++ {
		if spans[i][0] < spans[i-1][1] {
			return corrupt("page %d: cells overlap", n)
		}
	}
	return nil
}

// seekRowid finds the payload for rowid in a table tree.
func (db *DB) seekRowid(root uint32, rowid int64) ([]byte, bool, error) {
	n := root
	for depth := 0; ; depth++ {
		if depth > maxDepth {
			return nil, false, corrupt("B-tree is deeper than %d levels", maxDepth)
		}
		p, err := db.btreePage(n)
		if err != nil {
			return nil, false, err
		}
		if p.isIndex() {
			return nil, false, corrupt("page %d has the wrong B-tree type", n)
		}
		if p.interior() {
			var ierr error
			i := sort.Search(p.ncell, func(i int) bool {
				c, err := db.readCell(p, i, false)
				if err != nil {
					ierr = err
					return true
				}
				return c.rowid >= rowid
			})
			if ierr != nil {
				return nil, false, ierr
			}
			if i == p.ncell {
				n = p.right
			} else {
				c, err := db.readCell(p, i, false)
				if err != nil {
					return nil, false, err
				}
				n = c.left
			}
			continue
		}
		var ierr error
		i := sort.Search(p.ncell, func(i int) bool {
			c, err := db.readCell(p, i, false)
			if err != nil {
				ierr = err
				return true
			}
			return c.rowid >= rowid
		})
		if ierr != nil {
			return nil, false, ierr
		}
		if i == p.ncell {
			return nil, false, nil
		}
		c, err := db.readCell(p, i, true)
		if err != nil {
			return nil, false, err
		}
		if c.rowid != rowid {
			return nil, false, nil
		}
		return c.payload, true, nil
	}
}
