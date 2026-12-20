package buffer

// Bias says which way a Mark moves when text is inserted exactly at it.
type Bias int8

const (
	// Before keeps the mark before text inserted at it, like the start of
	// a selection or a bookmark.
	Before Bias = iota
	// After moves the mark past text inserted at it, like a cursor.
	After
)

// A Mark is an offset that follows edits: text inserted or deleted before
// it shifts it, and when the text around it is deleted it moves to where
// the deletion was. Use marks for cursors, selections, bookmarks and
// diagnostics. Undo and Redo move marks the same way as other edits.
//
// Each mark costs a little on every edit, so remove marks that are no
// longer needed.
type Mark struct {
	b    *Buffer
	off  int
	bias Bias
}

// NewMark returns a mark at off (clamped to the text) with the given bias.
func (b *Buffer) NewMark(off int, bias Bias) *Mark {
	m := &Mark{b: b, off: b.cur.clamp(off), bias: bias}
	b.marks = append(b.marks, m)
	return m
}

// Offset returns the mark's offset.
func (m *Mark) Offset() int { return m.off }

// Pos returns the mark's line and byte column.
func (m *Mark) Pos() Pos { return m.b.cur.Pos(m.off) }

// Set moves the mark to off, clamped to the text.
func (m *Mark) Set(off int) { m.off = m.b.cur.clamp(off) }

// Bias returns the mark's bias.
func (m *Mark) Bias() Bias { return m.bias }

// Remove detaches the mark from its buffer. It stops moving with edits.
func (m *Mark) Remove() {
	ms := m.b.marks
	for i, x := range ms {
		if x == m {
			ms[i] = ms[len(ms)-1]
			ms[len(ms)-1] = nil
			m.b.marks = ms[:len(ms)-1]
			return
		}
	}
}

func (m *Mark) adjust(c Change) {
	switch end := c.Off + c.Removed; {
	case m.off < c.Off:
	case m.off >= end && (m.off > c.Off || c.Removed > 0):
		m.off += c.Inserted - c.Removed
	default: // at the change, or inside the removed text
		m.off = c.Off
		if m.bias == After {
			m.off += c.Inserted
		}
	}
}
