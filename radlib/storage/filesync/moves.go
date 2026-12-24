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

// suspect is a file that may be another one than its record is about.
type suspect struct {
	side Side
	path string // of the record
	it   *item
}

type sizeTime struct{ size, mtime int64 }

// movedOver finds the files that may have been moved over another one of the
// same size and time. Without file numbers nothing about such a file shows it.
// But it has left its own place, so when a place that the state knows has lost
// its file, those of that side with the same size and time are read again.
func (pl *planner) movedOver() (list []suspect) {
	var gone [2]map[sizeTime]bool // made only when needed
	for p, rec := range pl.files {
		if rec.kind != kindFile {
			continue
		}
		for i, st := range rec.side {
			if st.id != 0 {
				continue
			}
			it, hidden := pl.sides[i].at(p)
			// A doubted stamp has no time, so then any time may be it.
			if hidden || it != nil && it.kind == kindFile && it.size == st.size && (it.mtime == st.mtime || st.mtime == noTime) {
				continue
			}
			if gone[i] == nil {
				gone[i] = make(map[sizeTime]bool)
			}
			gone[i][sizeTime{st.size, st.mtime}] = true
		}
	}
	if gone[A] == nil && gone[B] == nil {
		return nil
	}
	for p, rec := range pl.files {
		if rec.kind != kindFile {
			continue
		}
		for i, st := range rec.side {
			if st.id != 0 || gone[i] == nil {
				continue
			}
			it, _ := pl.sides[i].at(p)
			if it != nil && it.kind == kindFile && (gone[i][sizeTime{it.size, it.mtime}] || gone[i][sizeTime{it.size, noTime}]) {
				it.other = true
				list = append(list, suspect{Side(i), p, it})
			}
		}
	}
	return list
}

// unconfirmed returns the records of the suspects that were not found to be
// as they were, changed so that they are read again. The place that gave them
// away may be forgotten in this run, also when they are not synced in it.
func (pl *planner) unconfirmed(list []suspect) map[string]*record {
	var files map[string]*record
	for _, s := range list {
		rec := pl.files[s.path]
		if s.it.hash != nil && *s.it.hash == rec.hash {
			continue
		}
		if files == nil {
			files = make(map[string]*record)
		}
		n := files[s.path]
		if n == nil {
			c := *rec
			n, files[s.path] = &c, &c
		}
		n.side[s.side].seen = readAgain
	}
	return files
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
	families, err := pl.families(held, spared)
	if err != nil {
		return err
	}
	for i := range pl.sides {
		if err := pl.movesOn(Side(i), families, held); err != nil {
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

// place is a path while it has a certain content.
type place struct {
	path string
	hash digest
}

// family is one file, as the user sees it, with all the places that syncs of
// its moves have left it in, or may have, when they were cut off. Both sides
// have the same places, but perhaps not a file in each.
//
// Users who find a file twice may delete either copy. So that is a deletion
// of the file only if a side has none of them left.
type family struct {
	moves  []moved // what the state remembers, or will
	places []string
	size   int64
	hash   digest

	takes  []*step // the Deletes and Replaces that take it from a place
	has    [2]bool // now
	stays  [2]bool // after the plan, in one of the places
	unsure [2]bool // it may be in a place that cannot be read
	safe   bool    // it stays, or an edit of it does, where no later sync deletes it
	waits  [2]bool // its Deletes have to wait until everything can be read
	// open is how many of takes are not done yet, and one more if something is
	// unsure. After that the moves are over.
	open int
}

// took notes that one of the takes of f is done. It returns the moves that are
// over with that.
func (f *family) took() []moved {
	if f == nil {
		return nil
	}
	if f.open--; f.open == 0 {
		return f.moves
	}
	return nil
}

// families finds the files that interrupted moves have left in several places,
// and decides what stays of them.
func (pl *planner) families(held, spared map[*step]bool) (map[place]*family, error) {
	if len(pl.moved) == 0 {
		return nil, nil
	}
	of := make(map[place]*family)
	var list []*family
	for _, old := range pl.moved {
		m := old
		m.from, m.to = pl.respell(m.from), pl.respell(m.to)
		if m != old {
			pl.delMoved = append(pl.delMoved, old)
		}
		a, b := of[place{m.from, m.hash}], of[place{m.to, m.hash}]
		switch {
		case a == nil && b == nil:
			a = &family{size: m.size, hash: m.hash}
			list = append(list, a)
		case a == nil:
			a = b
		case b != nil && a != b:
			for _, p := range b.places {
				of[place{p, m.hash}] = a
			}
			a.moves, a.places = append(a.moves, b.moves...), append(a.places, b.places...)
			b.moves, b.places = nil, nil
		}
		a.moves = append(a.moves, m)
		for _, p := range []string{m.from, m.to} {
			if at := (place{p, m.hash}); of[at] == nil {
				of[at] = a
				a.places = append(a.places, p)
			}
		}
	}

	steps := make(map[heldAt]*step)
	for _, st := range pl.steps {
		if !st.hidden && (st.Op == Delete || st.Op == Replace || st.Op == Conflict) {
			steps[heldAt{st.Side, st.Path}] = st
		}
	}
	sizes := make(map[int64]bool)
	for _, f := range list {
		for _, p := range f.places {
			if err := pl.look(f, p, steps); err != nil {
				return nil, err
			}
		}
		if f.open = len(f.takes); f.unsure[A] || f.unsure[B] {
			f.open++
		}
		if f.atRisk() {
			sizes[f.size] = true
		}
	}

	// A file that was moved on to somewhere else stays too.
	var again [2]map[digest]bool
	var unread [2]map[int64]bool
	for i := range again {
		if len(sizes) > 0 {
			var err error
			if again[i], unread[i], err = pl.brings(Side(i), sizes); err != nil {
				return nil, err
			}
		}
	}
	// leave takes st out of the plan. Without its record, the file comes back to
	// the other side in the next run. That goes to disk before the first step.
	leave := func(f *family, st *step) {
		held[st], spared[st] = true, true
		pl.spare(st.Path)
		f.open--
	}
	known := make(map[moved]bool, len(pl.moved))
	for _, m := range pl.moved {
		known[m] = true
	}
	for _, f := range list {
		switch {
		case !f.atRisk() || again[A][f.hash] || again[B][f.hash]:
		case f.unsure[A] || f.unsure[B] || unread[A][f.size] || unread[B][f.size]:
			for i := range f.waits {
				if side := Side(i); !f.stays[i] {
					f.waits[i] = true
					if st := f.spare(side); st != nil && st.Op == Replace {
						leave(f, st) // new files do not wait
					}
				}
			}
		default:
			// One of the copies was deleted on each side. The older place, on
			// the side where the file was twice, stays.
			st := f.spare(A, B)
			leave(f, st)
			f.stays[st.Side] = true
		}
		for _, st := range f.takes {
			st.family = f
		}
		for _, m := range f.moves {
			switch {
			case f.open == 0 && known[m]:
				pl.delMoved = append(pl.delMoved, m)
			case f.open > 0 && !known[m]:
				pl.addMoved = append(pl.addMoved, m)
			}
		}
	}
	return of, nil
}

// look takes note of what the sides have in the place p of f, and what the
// plan does with it. steps are those that take files away.
func (pl *planner) look(f *family, p string, steps map[heldAt]*step) error {
	for i := range pl.sides {
		side := Side(i)
		has, err := pl.holds(side, p, f)
		if err != nil {
			return err
		}
		if has == unsure {
			f.unsure[side] = true
		}
		if has != yes {
			continue
		}
		f.has[side] = true
		st := steps[heldAt{side, p}]
		switch _, hidden := pl.find(side.other(), p); {
		case st == nil:
			f.stays[side] = true
			f.safe = f.safe || !hidden
		case st.Op == Conflict:
			f.safe = true // under another name
		default:
			f.takes = append(f.takes, st)
			// In the place that it was moved to, the other file is an edit of
			// this one. In the one that it was moved from, it is a new file.
			f.safe = f.safe || st.Op == Replace && !f.old(side, p)
		}
	}
	return nil
}

// old reports whether f was moved from p by the user of the other side.
func (f *family) old(side Side, p string) bool {
	return slices.ContainsFunc(f.moves, func(m moved) bool { return m.side == side && m.from == p })
}

// atRisk reports whether the plan, or a later one, may take f away though both
// sides still have a copy.
func (f *family) atRisk() bool {
	return len(f.takes) > 0 && !f.safe && (f.has[A] || f.unsure[A]) && (f.has[B] || f.unsure[B])
}

// spare returns the one of f.takes on these sides that is best left out, or
// nil if there is none.
func (f *family) spare(sides ...Side) *step {
	best, most := (*step)(nil), -1
	for _, st := range f.takes {
		if !slices.Contains(sides, st.Side) {
			continue
		}
		n := 0
		if st.Op == Delete { // else it stays as a conflict copy
			n += 2
		}
		if f.old(st.Side, st.Path) {
			n++
		}
		if n > most {
			best, most = st, n
		}
	}
	return best
}

// going is one file, as the user sees it, that the plan removes from a side.
type going struct {
	steps  []*step // the Deletes, or one Replace
	at     string  // without steps: perhaps moved away from here, see unseen
	family *family
	// loose is a Replace that need not wait, as there are old versions.
	loose bool
	taken bool
}

func (pl *planner) movesOn(side Side, families map[place]*family, held map[*step]bool) error {
	// What goes, by content. Deletions come first: one copy makes good for
	// one of them.
	byHash := make(map[digest][]*going)
	bySize := make(map[int64][]*going)
	groups := make(map[*family]*going)
	add := func(g *going, h digest, size int64) {
		byHash[h] = append(byHash[h], g)
		bySize[size] = append(bySize[size], g)
	}
	var last []*going // to be paired after the others
	for _, st := range pl.steps {
		if st.Op != Delete || st.Side != side || st.hidden {
			continue
		}
		f := st.family
		if f == nil {
			add(&going{steps: []*step{st}}, st.base, st.dst.size)
			continue
		}
		g := groups[f]
		switch {
		case f.stays[side] || f.waits[side]:
			pl.deletes[side]--
			if !f.stays[side] {
				held[st] = true
			}
			if g == nil && !slices.ContainsFunc(f.places, func(p string) bool { return !pl.away(side, p) }) {
				groups[f] = &going{at: st.Path, family: f} // it may have moved on
				last = append(last, groups[f])
			}
		case g != nil:
			pl.deletes[side]--
			g.steps = append(g.steps, st)
		default:
			groups[f] = &going{steps: []*step{st}, family: f}
			add(groups[f], st.base, st.dst.size)
		}
	}
	noOld := pl.s.opt.KeepOld < 0
	replaced := func() {
		for _, st := range pl.steps {
			if st.Op == Replace && st.Side == side && !st.hidden && !held[st] {
				add(&going{steps: []*step{st}, family: st.family, loose: !noOld}, st.base, st.dst.size)
			}
		}
	}
	if noOld {
		replaced()
	}
	for _, g := range last {
		add(g, g.family.hash, g.family.size)
	}
	// A file may be gone from a place that is hidden now on either side. If its
	// content turns up elsewhere, the run that finds it gone must know.
	for _, p := range pl.unseen() {
		rec := pl.files[p]
		p = pl.respell(p)
		if it, hidden := pl.find(side.other(), p); !hidden && it != nil && rec.side[side.other()].looksLike(it.node) {
			continue // not gone
		}
		if it, hidden := pl.find(side, p); !hidden && (it == nil || !rec.side[side].looksLike(it.node)) {
			continue
		}
		g := &going{at: p, family: families[place{p, rec.hash}]}
		if g.family != nil {
			if groups[g.family] != nil {
				continue
			}
			groups[g.family] = g
		}
		add(g, rec.hash, rec.side[side].size)
	}
	if !noOld {
		replaced()
	}
	if len(bySize) == 0 {
		return nil
	}
	// hold keeps what may be somewhere else.
	hold := func(g *going) {
		if g.taken || g.at != "" || g.loose {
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
			if g.at == "" && g.steps[0].Op == Replace && !g.loose {
				old := g.steps[0]
				if needs.comesAfter(st, old) {
					continue
				}
				needs.follow(old, st)
			}
			g.taken = true
			pl.goesTo(g, moved{side: side, to: st.Path, size: st.Size, hash: h})
			if g.at != "" || g.steps[0].Op == Replace {
				break
			}
			pl.deletes[side]--
			for _, d := range g.steps {
				// One has to wait. But not one that makes room for the copy.
				if d.phase == phaseDelete || !needs.comesAfter(st, d) {
					needs.follow(d, st)
					break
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
			if rec == nil || rec.kind != kindFile || !rec.side[side.other()].looksLike(it.node) || it.mayBeOther() {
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
			if !g.taken && g.at == "" && !g.loose {
				hold(g)
				break
			}
		}
	}

	return nil
}

// goesTo remembers that the file g is being moved, until all of it is gone from
// where it was.
func (pl *planner) goesTo(g *going, m moved) {
	m.from = g.at
	if g.at == "" {
		m.from = g.steps[0].Path
	}
	if m.from == m.to {
		return
	}
	pl.addMoved = append(pl.addMoved, m)
	f := g.family
	if f == nil {
		f = &family{open: len(g.steps)}
		for _, st := range g.steps {
			st.family = f
		}
	}
	f.moves = append(f.moves, m)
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

// holds reports whether a side has the content of f at p.
func (pl *planner) holds(side Side, p string, f *family) (answer, error) {
	it, blocked := pl.find(side, p)
	switch {
	case blocked:
		return unsure, nil
	case it == nil || it.kind != kindFile || it.size != f.size:
		return no, nil
	}
	h, err := pl.hash(side, it)
	switch {
	case err == errBlocked:
		return unsure, nil
	case err != nil:
		return no, err
	case h != f.hash:
		return no, nil
	}
	return yes, nil
}
