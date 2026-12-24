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
			if st.id != 0 || st.size == 0 { // all empty files are the same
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
		if rec == nil || s.it.hash != nil && *s.it.hash == rec.hash {
			continue // a new file by now, see cutOff, or as it was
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

// arrivals returns the steps that bring contents of these sizes to a side, and
// the sizes of which there are others that cannot be read.
func (pl *planner) arrivals(side Side, sizes map[int64]bool) (found map[digest][]*step, unread map[int64]bool, err error) {
	found, unread = make(map[digest][]*step), make(map[int64]bool)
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
			found[h] = append(found[h], st)
		}
	}
	return found, unread, nil
}

// spellings returns p, which is spelled as after the plan, and how it may be
// spelled in the state.
func (pl *planner) spellings(p string) []string {
	list := []string{p}
	for _, st := range slices.Backward(pl.renames) {
		if rest, ok := strings.CutPrefix(p, st.NewPath); ok && (rest == "" || rest[0] == '/') {
			p = st.Path + rest
			list = append(list, p)
		}
	}
	return list
}

// disown keeps the file at p out of the deletions for good: it stays, and as
// it has no record then, the next run takes it for a new one.
func (pl *planner) disown(p string) {
	for _, q := range pl.spellings(p) {
		pl.spared = append(pl.spared, q)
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
	fams, err := pl.families(held, spared)
	if err != nil {
		return err
	}
	for i := range pl.sides {
		if err := pl.movesOn(Side(i), fams, held); err != nil {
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
// its moves have left it in, or may have, when they were cut off.
//
// Users who find a file twice may delete either copy. So the file is deleted
// only if a side has none of them left.
type family struct {
	moves  []moved // what the state remembers, or will
	places []string
	size   int64
	hash   digest

	at     [2]map[string]bool // the places where it is now, or may be, or an edit of it is
	takes  []*step            // the Deletes and Replaces that take it from a place
	edits  []*step            // the Deletes of an edited copy
	has    [2]bool            // a copy, edited or not, or perhaps one
	stays  [2]bool            // a copy after the plan
	safe   bool               // it stays, or an edit of it does, where no later sync deletes it
	unsure bool               // a place cannot be read
	synced bool               // and that one was synced before, so a user may have deleted it there
	waits  [2]bool            // its Deletes have to wait until everything can be read
	onward [2]bool            // that user has moved it on, to a place that is not one of places
	// open is how many of takes are not done yet, and one more if something is
	// unsure. After that the moves are over.
	open int
}

// families are the files that interrupted moves have left in several places.
type families struct {
	at map[place]*family
	// onward are the copies that bring one to a place that its user moved it
	// on to.
	onward map[*step]*family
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

// joinMoves makes the families of the moves that the state remembers.
func (pl *planner) joinMoves() (of map[place]*family, list []*family) {
	of = make(map[place]*family)
	for _, old := range pl.moved {
		m := old
		m.from, m.to = pl.respell(m.from), pl.respell(m.to)
		if m != old {
			pl.delMoved = append(pl.delMoved, old)
		}
		a, b := of[place{m.from, m.hash}], of[place{m.to, m.hash}]
		switch {
		case a == nil && b == nil:
			a = &family{size: m.size, hash: m.hash, at: [2]map[string]bool{{}, {}}}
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
	return of, list
}

// families finds the files that interrupted moves have left in several places,
// and decides what stays of them.
func (pl *planner) families(held, spared map[*step]bool) (*families, error) {
	if len(pl.moved) == 0 {
		return &families{}, nil
	}
	of, list := pl.joinMoves()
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
		if f.open = len(f.takes); f.unsure {
			f.open++
		}
		if f.atRisk() {
			for _, st := range slices.Concat(f.takes, f.edits) {
				sizes[st.dst.size] = true
			}
		}
	}
	var again [2]map[digest][]*step
	var unread [2]map[int64]bool
	var others [2]map[digest]int
	if len(sizes) > 0 {
		for i := range again {
			var err error
			if again[i], unread[i], err = pl.arrivals(Side(i), sizes); err != nil {
				return nil, err
			}
			// One in a place of a family is a copy of that one.
			for h, list := range again[i] {
				again[i][h] = slices.DeleteFunc(list, func(st *step) bool { return of[place{st.Path, h}] != nil })
			}
		}
		others = otherGone(list, steps)
	}
	onward := make(map[*step]*family)
	// movedOn finds the copy for what the other user has taken from the place
	// of st without a trace. If there is one, it was moved on, else deleted.
	// One copy makes good for one file, and other files of the same content
	// that are gone come first: if there are too few copies for all, what
	// stays of this one is the one that was not moved.
	movedOn := func(f *family, st *step) bool {
		list := again[st.Side][st.base]
		if len(list) <= others[st.Side][st.base] {
			return false
		}
		if slices.Contains(f.takes, st) {
			onward[list[0]] = f
		} // else it is an edited copy, which is paired like other files
		again[st.Side][st.base] = list[1:]
		f.onward[st.Side.other()] = true
		return true
	}

	known := make(map[moved]bool, len(pl.moved))
	for _, m := range pl.moved {
		known[m] = true
	}
	for _, f := range list {
		if f.atRisk() {
			var by [2]bool // whose user took one of the copies
			deleted, unsure := []Side{}, f.unsure
			for _, st := range slices.Concat(f.edits, f.takes) {
				if user := st.Side.other(); !by[user] && !f.wentOn(st) {
					by[user] = true
					if !movedOn(f, st) {
						deleted = append(deleted, user)
						unsure = unsure || unread[st.Side][st.dst.size]
					}
				}
			}
			switch {
			case by != [2]bool{} && len(deleted) == 0:
			case unsure:
				for i := range f.waits {
					f.waits[i] = !f.stays[i]
				}
				// New files need not wait. But then an old one that may be
				// the last copy gets another name.
				if st := f.keep(deleted); st.Op == Replace && f.synced && !f.stays[st.Side] {
					held[st] = true
					pl.disown(st.Path)
					f.open--
				}
			default:
				// Both sides had a copy, and one was deleted. What its user
				// has kept stays. Without its record it comes back to the
				// other side in the next run. That goes to disk before the
				// first step.
				st := f.keep(deleted)
				held[st], spared[st] = true, true
				pl.disown(st.Path)
				f.stays[st.Side] = true
				f.open--
			}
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
	return &families{of, onward}, nil
}

// otherGone counts the files that steps take away from each side, by content,
// except for those that a family at risk loses.
func otherGone(list []*family, steps map[heldAt]*step) (n [2]map[digest]int) {
	n = [2]map[digest]int{{}, {}}
	known := make(map[*step]bool)
	for _, f := range list {
		for _, st := range slices.Concat(f.takes, f.edits) {
			known[st] = true
		}
		if f.atRisk() {
			continue
		}
		for i := range n {
			if slices.ContainsFunc(f.takes, func(st *step) bool { return st.Side == Side(i) && !f.wentOn(st) }) {
				n[i][f.hash]++
			}
		}
	}
	for _, st := range steps {
		if st.Op != Conflict && !known[st] {
			n[st.Side][st.base]++
		}
	}
	return n
}

// look takes note of what the sides have in the place p of f, and what the
// plan does with it. steps are those that take files away.
func (pl *planner) look(f *family, p string, steps map[heldAt]*step) error {
	// Where the file is no more than passing through, another one is a new one.
	latest := !slices.ContainsFunc(f.moves, func(m moved) bool { return m.from == p })
	for i := range pl.sides {
		side := Side(i)
		has, err := pl.holds(side, p, f)
		if err != nil {
			return err
		}
		st := steps[heldAt{side, p}]
		if has == no {
			if it, _ := pl.find(side, p); latest && it != nil && it.kind == kindFile {
				f.at[side][p] = true
				if st != nil && st.Op == Delete {
					f.has[side] = true
					f.edits = append(f.edits, st)
				}
			}
			continue
		}
		f.at[side][p], f.has[side] = true, true
		if has == unsure {
			f.unsure = true
			for _, q := range pl.spellings(p) {
				rec := pl.files[q]
				f.synced = f.synced || rec != nil && rec.hash == f.hash
			}
			continue
		}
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

// wentOn reports whether the file is gone from the place of st because it was
// moved to another one, where the other side still has it.
func (f *family) wentOn(st *step) bool {
	seen := map[string]bool{st.Path: true}
	todo := []string{st.Path}
	for len(todo) > 0 {
		p := todo[0]
		todo = todo[1:]
		for _, m := range f.moves {
			if m.from == p && !seen[m.to] {
				if f.at[st.Side.other()][m.to] {
					return true
				}
				seen[m.to] = true
				todo = append(todo, m.to)
			}
		}
	}
	return false
}

// atRisk reports whether the plan, or a later one, may take f away though both
// sides still have a copy.
func (f *family) atRisk() bool {
	return len(f.takes) > 0 && !f.safe && f.has[A] && f.has[B]
}

// keep returns the one of f.takes that is best left out. deleted are the sides
// whose users have deleted another copy.
func (f *family) keep(deleted []Side) *step {
	best, most := (*step)(nil), -1
	for _, st := range f.takes {
		n := 0
		if st.Op == Delete { // else it stays as a conflict copy
			n += 4
		}
		if slices.Contains(deleted, st.Side) {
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

func (pl *planner) movesOn(side Side, fams *families, held map[*step]bool) error {
	// What goes, by content. Deletions come first: one copy makes good for
	// one of them.
	byHash := make(map[digest][]*going)
	bySize := make(map[int64][]*going)
	byFamily := make(map[*family][]*going)
	groups := make(map[*family]*going) // but for Replaces
	add := func(g *going, h digest, size int64) {
		if g.family != nil {
			byFamily[g.family] = append(byFamily[g.family], g)
		}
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
		case f.onward[side]:
			pl.deletes[side]-- // this user still has it, elsewhere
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
		if it, hidden := pl.find(side.other(), p); !hidden && it != nil && rec.side[side.other()].looksLike(it.node) && !it.mayBeOther() {
			continue // not gone
		}
		if it, hidden := pl.find(side, p); !hidden && (it == nil || !rec.side[side].looksLike(it.node)) {
			continue
		}
		g := &going{at: p, family: fams.at[place{p, rec.hash}]}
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

	// Copies to a place of a family bring that one. They are paired first, and
	// with nothing else: files of equal content must not become one family.
	type arrival struct {
		st     *step
		hash   digest
		family *family
	}
	var known, others []arrival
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
		f := fams.at[place{st.Path, h}]
		if f == nil {
			f = fams.onward[st]
		}
		if f != nil {
			known = append(known, arrival{st, h, f})
		} else {
			others = append(others, arrival{st, h, nil})
		}
	}
	needs := newNeeds(pl.steps)
	for _, to := range slices.Concat(known, others) {
		st, h := to.st, to.hash
		for len(byHash[h]) > 0 && byHash[h][0].taken {
			byHash[h] = byHash[h][1:]
		}
		list := byHash[h]
		if to.family != nil {
			list = byFamily[to.family]
		}
		for _, g := range list {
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
			if err := pl.goesTo(g, moved{side: side, to: st.Path, size: st.Size, hash: h}); err != nil {
				return err
			}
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
func (pl *planner) goesTo(g *going, m moved) error {
	f, from := g.family, []string{g.at}
	if g.at == "" {
		from[0] = g.steps[0].Path
	}
	if f == nil {
		f = &family{size: m.size, hash: m.hash, open: len(g.steps)}
		for _, st := range g.steps {
			st.family = f
		}
	} else {
		from = f.places
	}
	for _, m.from = range from {
		has, err := pl.holds(m.side.other(), m.from, f)
		if err != nil {
			return err
		}
		if m.from != m.to && has != yes {
			pl.addMoved = append(pl.addMoved, m)
			f.moves = append(f.moves, m)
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
