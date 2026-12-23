package vt

// collectRefs frees the cluster and link ids no cell refers to: on either
// screen, in the history, in the line kept for the shell, in what a
// repaint keeps (see repaint), or (for links) in a saved or current
// cursor. Freed ids go back to their table's free
// list. It runs only when a table is full (see refill); if it frees less
// than an eighth of a table, that table waits for an eighth of its size
// in misses before the next collection.
func (s *Screen) collectRefs() {
	ct, lt := &s.clusters, &s.links
	usedC := make([]bool, len(ct.text))
	usedL := make([]bool, len(lt.keys))
	markRune := func(r rune) {
		if i := int(r) - clusterBase; i >= 0 && i < len(usedC) {
			usedC[i] = true
		}
	}
	markLink := func(id uint16) {
		if i := int(id) - 1; i >= 0 && i < len(usedL) {
			usedL[i] = true
		}
	}
	markLines := func(ls [][]Cell) {
		for _, l := range ls {
			for i := range l {
				markRune(l[i].Rune)
				markLink(l[i].Link)
			}
		}
	}
	for _, b := range []*buffer{s.primary, s.alt} {
		if b != nil {
			markLines(b.lines)
			markLink(b.saved.link)
		}
	}
	if s.editStash != nil {
		markLines(s.editStash.rows)
	}
	markLines(s.prompt.held)
	markLines(s.cleared.rows)
	markLink(s.cur.link)
	markRune(s.lastCell)
	markRune(s.lastRune)
	for i := 0; i < s.hist.n; i++ {
		s.hist.line(i).eachRef(markRune, markLink)
	}
	if r := &s.rep; r.on {
		markLines(r.other.lines)
		markLines(r.own)
		markLink(r.other.cur.link)
		markLink(r.pos.saved.link)
		for i := range r.other.hist.n {
			r.other.hist.line(i).eachRef(markRune, markLink)
		}
	}
	if c := s.hist.cache; c != nil {
		for i := range c {
			markLines([][]Cell{c[i].cells})
		}
	}

	ct.free = ct.free[:0]
	for i, u := range usedC {
		if u {
			continue
		}
		if k := ct.text[i]; k != "" {
			delete(ct.ids, k)
			ct.text[i] = ""
		}
		ct.free = append(ct.free, rune(clusterBase+i))
	}
	ct.wait = 0
	if n := max(len(ct.text)/8, 1); len(ct.free) < n {
		ct.wait = n
	}

	lt.free = lt.free[:0]
	for i, u := range usedL {
		if u {
			continue
		}
		if k := lt.keys[i]; k != "" {
			delete(lt.ids, k)
			lt.bytes -= len(k)
			lt.keys[i] = ""
		}
		lt.free = append(lt.free, uint16(i+1))
	}
	lt.wait = 0
	if n := max(len(lt.keys)/8, 1); len(lt.free) < n || lt.bytes > maxLinkBytes/8*7 {
		lt.wait = n
	}
}
