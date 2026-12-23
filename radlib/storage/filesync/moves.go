package filesync

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
)

// miss notes that the files at a path do not get to the other side in this
// run, because something there cannot be read.
func (pl *planner) miss(x [2]*item) {
	pl.unread = true
	var walk func(side Side, it *item)
	walk = func(side Side, it *item) {
		switch {
		case it == nil || it.rule:
			return
		case it.kind == kindFile:
			pl.missed[side] = append(pl.missed[side], it)
			return
		case it.kind == kindDir && it.kids != nil:
			for _, k := range it.kids {
				walk(side, k)
			}
			return
		}
		// Something that nothing is known about, or a folder that cannot be
		// listed. Without old versions, a file that was moved there must not
		// go from the other side.
		if pl.s.opt.KeepOld < 0 && !(it.kind == kindDir && systemFolder(it.path) && errors.Is(it.err, fs.ErrPermission)) {
			pl.blind[side] = true
		}
	}
	walk(A, x[A])
	walk(B, x[B])
}

// systemFolder reports whether p is in one of the folders that systems keep at
// the top of a drive and do not open to everybody. Nobody moves files there.
func systemFolder(p string) bool {
	top, _, _ := strings.Cut(strings.ToLower(p), "/")
	switch top {
	case "lost+found", "system volume information", "$recycle.bin", ".trash", ".trashes",
		".documentrevisions-v100", ".spotlight-v100", ".temporaryitems", ".fseventsd":
		return true
	}
	return strings.HasPrefix(top, ".trash-") // of another user
}

// find returns what the scan found at p, or nil, and whether that may be
// wrong because something cannot be read. What is not synced is not there.
func (s *scanned) find(p string) (it *item, blocked bool) {
	it = s.root
	for _, name := range strings.Split(p, "/") {
		if it.blocked {
			return nil, true
		}
		if it = it.kids[name]; it == nil || it.rule {
			return nil, false
		}
	}
	return it, it.blocked
}

// brings returns which contents of these sizes the plan brings to a side, and
// the sizes of which that is not known because a file cannot be read.
func (pl *planner) brings(side Side, sizes map[int64]bool) (found map[digest]bool, unread map[int64]bool, err error) {
	found, unread = make(map[digest]bool), make(map[int64]bool)
	for _, st := range pl.steps {
		if st.Op != Copy && st.Op != Replace || st.Side != side || st.hidden || !sizes[st.Size] {
			continue
		}
		if st.src.blocked {
			unread[st.Size] = true
			continue
		}
		h, err := pl.hash(side.other(), st.src)
		if err == errBlocked {
			unread[st.Size] = true
		} else if err != nil {
			return nil, nil, err
		} else {
			found[h] = true
		}
	}
	return found, unread, nil
}

// spare keeps the file at p out of the deletions for good: it stays, and as
// it has no record then, the next run takes it for a new one. p is spelled as
// after the plan. The record may have any spelling that leads to that one.
func (pl *planner) spare(p string) {
	pl.spared = append(pl.spared, p)
	for _, st := range slices.Backward(pl.renames) {
		if rest, ok := strings.CutPrefix(p, st.NewPath); ok && (rest == "" || rest[0] == '/') {
			p = st.Path + rest
			pl.spared = append(pl.spared, p)
		}
	}
	for _, q := range pl.spared {
		for _, st := range pl.renames {
			if st.files[q] != nil {
				st.files[q] = nil
			}
		}
	}
}

// movedOn reports whether an interrupted run has already brought the file of m
// from its new place to a next one, where both sides keep it. other has the
// Deletes of the other side.
func (pl *planner) movedOn(side Side, m moved, other map[string]*step) bool {
	return slices.ContainsFunc(pl.moved, func(n moved) bool {
		to := pl.respell(n.to)
		return n.side == side.other() && n.hash == m.hash && pl.respell(n.from) == m.to &&
			other[to] == nil && !pl.away(side, to) && !pl.away(side.other(), to)
	})
}

// respell returns p with the spelling that its folders and itself will have
// after the plan. The scans, the records and what is remembered may have the
// one of before.
func (pl *planner) respell(p string) string {
	for _, st := range pl.renames {
		if rest, ok := strings.CutPrefix(p, st.Path); ok && (rest == "" || rest[0] == '/') {
			p = st.NewPath + rest
		}
	}
	return p
}

// find is scanned.find for a path as it will be spelled after the plan.
func (pl *planner) find(side Side, p string) (it *item, blocked bool) {
	for _, st := range slices.Backward(pl.renames) {
		if rest, ok := strings.CutPrefix(p, st.NewPath); st.Side == side && ok && (rest == "" || rest[0] == '/') {
			p = st.Path + rest
		}
	}
	return pl.sides[side].find(p)
}

// away reports whether the other side may have no file at p.
func (pl *planner) away(side Side, p string) bool {
	it, blocked := pl.find(side.other(), p)
	return blocked || it == nil || it.kind != kindFile
}

// unseen returns the files of the last sync whose paths are hidden on one of
// the sides, because something there cannot be read.
func (pl *planner) unseen() []string {
	if !pl.unread {
		return nil
	}
	var list []string
	for p, rec := range pl.files {
		if rec.kind != kindFile {
			continue
		}
		_, a := pl.find(A, pl.respell(p))
		_, b := pl.find(B, pl.respell(p))
		if a || b {
			list = append(list, p)
		}
	}
	slices.Sort(list)
	return list
}

// moves finds the deletions whose content stays on that side under another
// name: in a new file, or in one that it replaces. They are no deletions to
// the user, so they do not count, and they wait for the copy.
//
// If the content cannot be brought to its new place in this run, the old one
// stays as well.
//
// Without old versions, a Replace is a deletion of what it replaces. So it
// waits in the same way, as in a row of log files where each takes the name
// of the next. Only in a ring, as when two files change places, one has to go
// first.
func (pl *planner) moves() error {
	held := make(map[*step]bool)
	spared := make(map[*step]bool) // those of held that just stay, which is no error
	for i := range pl.sides {
		if err := pl.movesOn(Side(i), held, spared); err != nil {
			return err
		}
	}
	if len(held) == 0 {
		return nil
	}
	// What waits for one of them stays too, and so do the folders that it is
	// in, and what waits for those.
	full := make(map[heldAt]bool)
	for more := true; more; {
		seen := make(map[*step]bool)
		var stuck func(st *step) bool
		stuck = func(st *step) bool {
			if !seen[st] {
				seen[st] = true
				held[st] = held[st] || slices.ContainsFunc(st.needs, stuck)
			}
			return held[st]
		}
		for _, st := range pl.steps {
			if !stuck(st) {
				continue
			}
			for d := dirOf(st.Path); d != "" && !full[heldAt{st.Side, d}]; d = dirOf(d) {
				full[heldAt{st.Side, d}] = true
			}
		}
		more = false
		for _, st := range pl.steps {
			if st.Op == Rmdir && !st.hidden && !held[st] && full[heldAt{st.Side, st.Path}] {
				held[st], more = true, true
			}
		}
	}
	pl.steps = slices.DeleteFunc(pl.steps, func(st *step) bool {
		if held[st] && !spared[st] && !st.hidden && (st.Op == Delete || st.Op == Replace) {
			pl.fail(st.Side, st.Path, ErrKept)
		}
		return held[st]
	})
	return nil
}

// going is one file, as the user sees it, that the plan removes from a side.
// It has several places when a move of it was interrupted.
type going struct {
	steps []*step // the Deletes, or one Replace
	at    string  // without steps: perhaps moved away from here, see hidden
	taken bool
}

// place is a path while it has a certain content.
type place struct {
	path string
	hash digest
}

func (pl *planner) movesOn(side Side, held, spared map[*step]bool) error {
	dels := make(map[string]*step)
	other := make(map[string]*step) // the Deletes of the other side
	gone := make(map[string]bool)   // what no longer is what it was after the plan
	for _, st := range pl.steps {
		if st.Side != side || st.hidden {
			if st.Op == Delete && !st.hidden {
				other[st.Path] = st
			}
			continue
		}
		switch st.Op {
		case Delete:
			dels[st.Path] = st
			gone[st.Path] = true
		case Replace, Conflict:
			gone[st.Path] = true
		}
	}

	// The moves of interrupted runs. The two places of one hold the same
	// file, so if one of them stays, the other one is no deletion.
	parent := make(map[place]place)
	root := func(p place) place {
		for {
			q, ok := parent[p]
			if !ok {
				return p
			}
			p = q
		}
	}
	stays := make(map[place]bool) // by root
	later := make(map[place]bool) // by root: cannot be brought to its new place now
	var kept, respelled []moved
	var lone []moved // the copy was made, and deleted again
	members := make(map[place]bool)
	for _, m := range pl.moved {
		if m.side != side {
			continue
		}
		old := m
		if m.from, m.to = pl.respell(m.from), pl.respell(m.to); m != old {
			pl.delMoved = append(pl.delMoved, old)
		}
		from, err := pl.holds(side, m.from, &m)
		if err != nil {
			return err
		}
		to, err := pl.holds(side, m.to, &m)
		if err != nil {
			return err
		}
		_, hidden := pl.find(side.other(), m.to)
		if hidden && to == no {
			to = unsure
		}
		if _, h := pl.find(side.other(), m.from); h {
			hidden = true
		}
		if st, back := dels[m.from], other[m.to]; from == yes && to == no && !hidden && st != nil && back != nil && back.base == m.hash {
			lone = append(lone, m)
			continue
		}
		if from == no || to == no || from == yes && to == yes && !hidden && dels[m.from] == nil && dels[m.to] == nil {
			pl.delMoved = append(pl.delMoved, m)
			continue
		}
		kept = append(kept, m)
		if m != old {
			respelled = append(respelled, m)
		}
		if st := dels[m.from]; st != nil {
			st.moved = append(st.moved, m)
		}
		a, b := place{m.from, m.hash}, place{m.to, m.hash}
		members[a], members[b] = true, true
		a, b = root(a), root(b)
		if a != b {
			parent[a] = b
			stays[b], later[b] = stays[b] || stays[a], later[b] || later[a]
		}
		if to == yes {
			stays[b] = stays[b] || from == yes && !gone[m.from] || !gone[m.to]
		} else {
			later[b] = true
		}
	}
	there := make(map[place]bool)      // by root: the other side still has it in one of them
	linked := make(map[place][]string) // by root: all places of one file, some of them hidden
	for p := range members {
		linked[root(p)] = append(linked[root(p)], p.path)
		if !pl.away(side, p.path) {
			there[root(p)] = true
		}
	}

	// After a move was cut off, its side has the file twice. If one of the two
	// is deleted there, the user wants to keep the other one. So the old place
	// stays, and without its record it comes back to the other side in the next
	// run.
	if len(lone) > 0 {
		sizes := make(map[int64]bool)
		for _, m := range lone {
			sizes[m.size] = true
		}
		again, unread, err := pl.brings(side.other(), sizes)
		if err != nil {
			return err
		}
		for _, m := range lone {
			st, r := dels[m.from], root(place{m.from, m.hash})
			onward := again[m.hash] || pl.movedOn(side, m, other)
			if onward || unread[m.size] {
				// Not deleted, but moved on, or nobody knows. Until that is
				// done, the new place may still be deleted, so this is not
				// forgotten.
				pl.addMoved = append(pl.addMoved, m)
				st.moved = append(st.moved, m)
				held[st] = held[st] || !onward
				continue
			}
			pl.delMoved = append(pl.delMoved, m)
			if stays[r] {
				continue
			}
			stays[r] = true
			held[st], spared[st] = true, true
			// This goes to disk before the first step, together with the move.
			pl.spare(m.from)
		}
	}

	// What goes, by content. Deletions come first: one copy makes good for
	// one of them.
	byHash := make(map[digest][]*going)
	bySize := make(map[int64][]*going)
	groups := make(map[place]*going)
	add := func(g *going, h digest, size int64) {
		byHash[h] = append(byHash[h], g)
		bySize[size] = append(bySize[size], g)
	}
	var last []*step // to be paired after the others
	for _, st := range pl.steps {
		if st.Op != Delete || st.Side != side || st.hidden {
			continue
		}
		r := root(place{st.Path, st.base})
		g := groups[r]
		switch {
		case stays[r] || later[r]:
			pl.deletes[side]--
			if !stays[r] {
				held[st] = true
			}
			if g == nil && !there[r] {
				groups[r] = &going{at: st.Path} // it may have moved on
				last = append(last, st)
			}
		case g != nil:
			pl.deletes[side]--
			g.steps = append(g.steps, st)
		default:
			groups[r] = &going{steps: []*step{st}}
			add(groups[r], st.base, st.dst.size)
		}
	}
	if pl.s.opt.KeepOld < 0 {
		for _, st := range pl.steps {
			if st.Op == Replace && st.Side == side && !st.hidden {
				add(&going{steps: []*step{st}}, st.base, st.dst.size)
			}
		}
	}
	for _, st := range last {
		add(groups[root(place{st.Path, st.base})], st.base, st.dst.size)
	}
	// A file may be gone from a place that is hidden now on either side. If its
	// content turns up elsewhere, the run that finds it gone must know.
	for _, p := range pl.unseen() {
		rec := pl.files[p]
		p = pl.respell(p)
		if !pl.away(side, p) {
			continue
		}
		if it, hidden := pl.find(side, p); !hidden && (it == nil || !rec.side[side].looksLike(it.node)) {
			continue
		}
		if r := root(place{p, rec.hash}); groups[r] == nil {
			groups[r] = &going{at: p}
			add(groups[r], rec.hash, rec.side[side].size)
		}
	}
	if len(bySize) == 0 {
		pl.addMoved = append(pl.addMoved, respelled...)
		return nil
	}
	// hold keeps what may be somewhere else.
	hold := func(g *going) {
		if g.taken || g.at != "" {
			return
		}
		g.taken = true
		if g.steps[0].Op == Delete {
			pl.deletes[side]--
		}
		for _, st := range g.steps {
			held[st] = true
		}
	}

	needs := newNeeds(pl.steps)
	for _, st := range pl.steps {
		if st.Op != Copy && st.Op != Replace || st.Side != side || st.hidden || bySize[st.Size] == nil {
			continue
		}
		if err := pl.ctx.Err(); err != nil {
			return fmt.Errorf("filesync: %w", err)
		}
		h, err := pl.hash(side.other(), st.src)
		if err == errBlocked {
			// Not this time. The next run plans the copy again, and with it
			// what waits for it.
			held[st] = true
			pl.missed[side.other()] = append(pl.missed[side.other()], st.src)
			continue
		}
		if err != nil {
			return err
		}
		for len(byHash[h]) > 0 && byHash[h][0].taken {
			byHash[h] = byHash[h][1:]
		}
		for _, g := range byHash[h] {
			if g.taken {
				continue
			}
			if g.at == "" && g.steps[0].Op == Replace {
				old := g.steps[0]
				if needs.comesAfter(st, old) {
					continue
				}
				needs.follow(old, st)
				g.taken = true
				break
			}
			g.taken = true
			m := moved{side: side, to: st.Path, size: st.Size, hash: h}
			places := []string{g.at}
			if g.at == "" {
				places[0] = g.steps[0].Path
				pl.deletes[side]--
			}
			if all := linked[root(place{places[0], h})]; all != nil {
				places = all
			}
			for _, m.from = range places {
				if m.from != m.to && pl.away(side, m.from) {
					pl.addMoved = append(pl.addMoved, m)
				}
			}
			waits := false
			for _, d := range g.steps {
				m.from = d.Path
				d.moved = append(d.moved, m)
				// One has to wait. But not one that makes room for the copy.
				if !waits && (d.phase == phaseDelete || !needs.comesAfter(st, d)) {
					waits = true
					needs.follow(d, st)
				}
			}
			break
		}
	}

	if pl.blind[side.other()] {
		// A file whose place another synced one took was likely moved on. One
		// with new content was likely edited, so that does not wait.
		synced := make(map[digest]bool)
		for _, rec := range pl.files {
			if rec.kind == kindFile {
				synced[rec.hash] = true
			}
		}
		for _, gs := range bySize {
			for _, g := range gs {
				if g.at == "" && !g.taken && g.steps[0].Op == Replace {
					h, err := pl.hash(side.other(), g.steps[0].src)
					if err != nil && err != errBlocked {
						return err
					}
					if err == nil && !synced[h] {
						continue
					}
				}
				hold(g)
			}
		}
	}
	holdSize := func(size int64) {
		for _, g := range bySize[size] {
			hold(g)
		}
		delete(bySize, size) // done
	}
	for _, it := range pl.missed[side.other()] {
		if bySize[it.size] == nil {
			continue
		}
		rec := pl.files[it.path]
		if it.blocked && it.hash == nil {
			if rec == nil || rec.kind != kindFile || !rec.side[side.other()].looksLike(it.node) {
				holdSize(it.size) // it may be any of these
			} // else it was there at the last sync
			continue
		}
		h, err := pl.hash(side.other(), it)
		if err == errBlocked {
			holdSize(it.size)
			continue
		}
		if err != nil {
			return err
		}
		if rec != nil && rec.kind == kindFile && rec.hash == h {
			continue
		}
		for len(byHash[h]) > 0 {
			g := byHash[h][0]
			byHash[h] = byHash[h][1:]
			if !g.taken && g.at == "" {
				hold(g)
				break
			}
		}
	}

	// A new place is that of one file only.
	places := make(map[string]bool)
	for _, m := range pl.addMoved {
		if m.side == side {
			places[m.to] = true
		}
	}
	for _, m := range kept {
		if places[m.to] {
			pl.delMoved = append(pl.delMoved, m)
		}
	}
	for _, m := range respelled {
		if !places[m.to] {
			pl.addMoved = append(pl.addMoved, m)
		}
	}
	return nil
}

// needs knows what has to come before what.
type needs struct {
	early removals
	// Steps that depend on each other in any way, near or far, are in one
	// group. Most are not, and then there is nothing to look for.
	parent map[*step]*step
	needed map[*step]bool // something waits for it
}

func newNeeds(steps []*step) *needs {
	n := &needs{early: earlyIn(steps), parent: make(map[*step]*step), needed: make(map[*step]bool)}
	for _, st := range steps {
		for _, on := range st.needs {
			n.join(st, on)
		}
		for _, on := range n.early.below(st) {
			n.join(st, on)
		}
	}
	return n
}

func (n *needs) root(st *step) *step {
	for n.parent[st] != nil {
		if up := n.parent[n.parent[st]]; up != nil {
			n.parent[st] = up
		}
		st = n.parent[st]
	}
	return st
}

func (n *needs) join(st, on *step) {
	n.needed[on] = true
	if a, b := n.root(st), n.root(on); a != b {
		n.parent[a] = b
	}
}

// follow makes st wait for on, and run after it.
func (n *needs) follow(st, on *step) {
	st.needs, st.follows = append(st.needs, on), on
	n.join(st, on)
}

// comesAfter reports whether st has to come after old.
func (n *needs) comesAfter(st, old *step) bool {
	if st == old {
		return true
	}
	if !n.needed[old] || n.root(st) != n.root(old) {
		return false
	}
	seen := make(map[*step]bool)
	todo := []*step{st}
	for len(todo) > 0 {
		st := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if st == old {
			return true
		}
		if !seen[st] {
			seen[st] = true
			todo = append(append(todo, st.needs...), n.early.below(st)...)
		}
	}
	return false
}

type answer int

const (
	no answer = iota
	yes
	unsure
)

// holds reports whether a side has the content of m at p.
func (pl *planner) holds(side Side, p string, m *moved) (answer, error) {
	it, blocked := pl.find(side, p)
	switch {
	case blocked:
		return unsure, nil
	case it == nil || it.kind != kindFile || it.size != m.size:
		return no, nil
	}
	h, err := pl.hash(side, it)
	switch {
	case err == errBlocked:
		return unsure, nil
	case err != nil:
		return no, err
	case h != m.hash:
		return no, nil
	}
	return yes, nil
}
