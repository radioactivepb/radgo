package diff

import "strings"

// applier holds the state of one Apply call.
type applier struct {
	o    ApplyOptions
	work int64
	ids  map[string]int
	text []int // line ids of the text
}

// id returns the comparison id of a line: the line itself, or with
// IgnoreBlanks its blank runs collapsed and trailing blanks dropped.
func (a *applier) id(l string) int {
	if a.o.IgnoreBlanks {
		l = squeezeBlanks(l)
	}
	id, ok := a.ids[l]
	if !ok {
		id = len(a.ids)
		a.ids[l] = id
	}
	return id
}

// squeezeBlanks turns each run of spaces and tabs into one space and
// drops those before the line end, as patch -l compares lines.
func squeezeBlanks(l string) string {
	body, end := l, ""
	if strings.HasSuffix(body, "\r\n") {
		body, end = body[:len(body)-2], "\r\n"
	} else if strings.HasSuffix(body, "\n") {
		body, end = body[:len(body)-1], "\n"
	}
	var b strings.Builder
	blank := false
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c == ' ' || c == '\t' {
			blank = true
			continue
		}
		if blank {
			b.WriteByte(' ')
			blank = false
		}
		b.WriteByte(c)
	}
	return b.String() + end
}

// prepared is a hunk ready to be placed.
type prepared struct {
	lines    []Line
	old      []int // ids of the Equal and Delete lines
	pre, suf int   // leading and trailing context lines
}

func (a *applier) prepare(h *Hunk) prepared {
	p := prepared{lines: h.Lines}
	for _, l := range h.Lines {
		if l.Op != Insert {
			p.old = append(p.old, a.id(l.Text))
		}
	}
	for p.pre < len(h.Lines) && h.Lines[p.pre].Op == Equal {
		p.pre++
	}
	for p.suf < len(h.Lines)-p.pre && h.Lines[len(h.Lines)-1-p.suf].Op == Equal {
		p.suf++
	}
	return p
}

// place is where a hunk fits.
type place struct {
	at       int // text line index of the first old line kept
	top, bot int // context lines ignored at the top and bottom
	fuzz     int
}

// search finds where p fits, starting at line expected (where its first
// line would be) and never before line lo. ok is false if it fits
// nowhere; exhausted is set when the work budget ran out.
func (a *applier) search(p prepared, expected, lo, fuzzFrom, fuzzTo int) (pl place, ok, exhausted bool) {
	vtop, vbot := 0, 0 // missing context that anchors a hunk to an end
	if p.pre < p.suf {
		vtop = p.suf - p.pre
	} else if p.suf < p.pre {
		vbot = p.pre - p.suf
	}
	n := len(a.text)
	for fuzz := fuzzFrom; fuzz <= fuzzTo; fuzz++ {
		top := min(p.pre, max(0, fuzz-vtop))
		bot := min(p.suf, max(0, fuzz-vbot))
		anchorTop, anchorBot := vtop > fuzz, vbot > fuzz
		if fuzz > fuzzFrom && fuzz > 0 && top == min(p.pre, max(0, fuzz-1-vtop)) &&
			bot == min(p.suf, max(0, fuzz-1-vbot)) && anchorTop == (vtop > fuzz-1) && anchorBot == (vbot > fuzz-1) {
			continue // nothing new to try at this fuzz
		}
		old := p.old[top : len(p.old)-bot]
		first := expected + top
		hi := n - len(old)
		if hi < lo {
			continue
		}
		try := func(at int) bool {
			// The hunk, ignored context included, must not start before
			// the text, as patch requires.
			if at-top < lo || at > hi || at-top < 0 || a.o.NoOffset && at != first ||
				anchorTop && at != 0 || anchorBot && at+len(old) != n {
				return false
			}
			a.work--
			for i, id := range old {
				if a.text[at+i] != id {
					a.work -= int64(i)
					return false
				}
			}
			a.work -= int64(len(old))
			return true
		}
		switch {
		case anchorTop:
			if try(0) {
				return place{0, top, bot, fuzz}, true, false
			}
		case anchorBot:
			if try(n - len(old)) {
				return place{n - len(old), top, bot, fuzz}, true, false
			}
		default:
			if a.o.NoOffset {
				if try(first) {
					return place{first, top, bot, fuzz}, true, false
				}
				break
			}
			// Only lines [low, hi] can start the hunk. Search outward from
			// first, starting at the first distance that reaches that
			// range: the header's line number can be far past the text
			// (up to 2^30), and the distances in between would each cost
			// a loop turn but no work (#567). The bounds are compared as
			// distances so first+d cannot overflow on 32-bit systems.
			low := max(lo, 0) + top
			up, down := hi-first, first-low // farthest d on each side
			for d := max(0, -up, -down); d <= up || d <= down; d++ {
				if d <= up && try(first+d) {
					return place{first + d, top, bot, fuzz}, true, false
				}
				if d > 0 && d <= down && try(first-d) {
					return place{first - d, top, bot, fuzz}, true, false
				}
				if a.work < 0 {
					return pl, false, true
				}
			}
		}
		if a.work < 0 {
			return pl, false, true
		}
	}
	return pl, false, false
}

func (a *applier) apply(text []byte, f *FilePatch) (*ApplyResult, error) {
	lines := SplitLines(string(text))
	a.text = make([]int, len(lines))
	for i, l := range lines {
		a.text[i] = a.id(l)
	}
	res := &ApplyResult{Hunks: make([]HunkResult, len(f.Hunks))}
	rejectAll := func(reason string, reversed bool) (*ApplyResult, error) {
		res.Text = append([]byte{}, text...)
		e := &RejectError{Name: f.Path(0), Total: len(f.Hunks), Reason: reason}
		for i := range res.Hunks {
			res.Hunks[i] = HunkResult{Reversed: reversed}
			e.Hunks = append(e.Hunks, i+1)
		}
		return res, e
	}
	if f.Created && len(text) > 0 {
		var want strings.Builder
		for _, h := range f.Hunks {
			for _, l := range h.Lines {
				if l.Op != Delete {
					want.WriteString(l.Text)
				}
			}
		}
		return rejectAll("file to be created already exists", want.String() == string(text))
	}

	var out strings.Builder
	out.Grow(len(text))
	pos, lastOffset := 0, 0
	delta := 0 // lines added by the hunks applied so far
	var rejected []int
	for hi, h := range f.Hunks {
		p := a.prepare(h)
		expected := h.oldBegin() + lastOffset
		var pl place
		var ok bool
		if hi == 0 {
			// The first hunk is also tried reversed, at each fuzz level
			// after it failed forward at that level, as patch does.
			var rp *prepared
			for fuzz := 0; fuzz <= a.o.Fuzz && !ok; fuzz++ {
				var exhausted bool
				pl, ok, exhausted = a.search(p, expected, pos, fuzz, fuzz)
				if exhausted {
					return nil, &LimitError{Limit: "ApplyOptions.MaxWork", Max: a.o.MaxWork}
				}
				if ok {
					break
				}
				if rp == nil {
					r := a.prepare(f.Reverse().Hunks[0])
					rp = &r
				}
				_, rok, exhausted := a.search(*rp, h.newBegin(), 0, fuzz, fuzz)
				if exhausted {
					return nil, &LimitError{Limit: "ApplyOptions.MaxWork", Max: a.o.MaxWork}
				}
				if rok {
					return rejectAll("patch appears to be already applied", true)
				}
			}
		} else {
			var exhausted bool
			pl, ok, exhausted = a.search(p, expected, pos, 0, a.o.Fuzz)
			if exhausted {
				return nil, &LimitError{Limit: "ApplyOptions.MaxWork", Max: a.o.MaxWork}
			}
		}
		if !ok {
			rejected = append(rejected, hi+1)
			continue
		}
		for _, l := range lines[pos:pl.at] {
			out.WriteString(l)
		}
		// Lines up to the hunk's last change are written now; its
		// trailing context stays in the text, where the next hunk's
		// leading context may match it again, as with patch.
		t := pl.at
		body := p.lines[pl.top : len(p.lines)-pl.bot]
		for len(body) > 0 && body[len(body)-1].Op == Equal {
			body = body[:len(body)-1]
		}
		for _, l := range body {
			switch l.Op {
			case Equal:
				out.WriteString(lines[t])
				t++
			case Delete:
				t++
			case Insert:
				out.WriteString(l.Text)
			}
		}
		pos = t
		offset := pl.at - pl.top - h.oldBegin()
		lastOffset = offset
		// Line is where the hunk's first line is in the patched text.
		res.Hunks[hi] = HunkResult{Applied: true, Line: pl.at - pl.top + 1 + delta, Offset: offset, Fuzz: pl.fuzz}
		delta += h.NewLines - h.OldLines
	}
	for _, l := range lines[pos:] {
		out.WriteString(l)
	}
	res.Text = []byte(out.String())
	if len(rejected) > 0 {
		return res, &RejectError{Name: f.Path(0), Hunks: rejected, Total: len(f.Hunks)}
	}
	return res, nil
}
