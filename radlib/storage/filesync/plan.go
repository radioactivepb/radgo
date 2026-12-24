package filesync

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// run is one Plan or Apply.
type run struct {
	s        *Syncer
	ctx      context.Context
	trees    [2]tree
	rootNode [2]node
	now      time.Time
	prog     Progress
	skipped  []Problem
	failed   []Problem
	buf      []byte
}

func (s *Syncer) start(ctx context.Context) (*run, error) {
	if s.closed {
		return nil, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("filesync: %w", err)
	}
	r := &run{s: s, ctx: ctx, now: s.now()}
	for i, f := range s.folders {
		t, err := f.open()
		if err == nil {
			if s.wrap != nil {
				t = s.wrap(Side(i), t)
			}
			r.trees[i] = t
			r.rootNode[i], err = t.lstat("")
		}
		if err != nil {
			r.end()
			return nil, fmt.Errorf("filesync: folder %v: %w", Side(i), err)
		}
	}
	return r, nil
}

func (r *run) end() {
	for _, t := range r.trees {
		if t != nil {
			t.close()
		}
	}
}

func (r *run) skip(side Side, p string, err error) {
	r.skipped = append(r.skipped, Problem{side, p, err})
}

func (r *run) fail(side Side, p string, err error) {
	r.failed = append(r.failed, Problem{side, p, err})
}

func (r *run) progress(stage Stage, side Side, p string) {
	if r.prog.Stage != stage {
		r.prog = Progress{Stage: stage}
	}
	r.prog.Side, r.prog.Path = side, p
	if stage != Applying {
		r.prog.Done++
	}
	r.report()
}

func (r *run) report() {
	if r.s.opt.OnProgress != nil {
		r.s.opt.OnProgress(r.prog)
	}
}

// phase orders the steps of a run.
type phase int

const (
	phaseRename phase = iota
	phaseConflict
	phaseEarly // removals that make room for something of another kind
	phaseMkdir
	phaseCopy
	phaseRecord
	phaseDelete
	phaseRmdir
)

// step is an Action with what Apply needs to do it safely.
type step struct {
	Action
	phase  phase
	hidden bool // only the state changes; not shown in the plan

	src *item // the file on the other side (Copy, Replace), or the renamed one
	dst *item // the file that is replaced or removed

	base  digest // what dst must hold: the content of the last sync
	needs []*step
	after *step // Copy of a conflict copy: the Conflict step, which has the final name
	// follows is the Copy or Replace, one of needs, that brings what this
	// Replace removes to its new place. See moves.
	follows *step
	family  *family // Delete, Replace: what the state remembers of moves of the file

	equal [2]*item // a hidden step: files found to be equal, now first recorded

	// State changes once the step is done.
	files map[string]*record

	restore *aside // Restore: the journal entry, or nil when there is none
	kept    *kept  // Restore: or the old version that was written to
	done    bool
}

// base is the tree of records.
type baseNode struct {
	rec  *record
	kids map[string]*baseNode
}

func (b *baseNode) kid(name string) *baseNode {
	if b == nil {
		return nil
	}
	return b.kids[name]
}

func (b *baseNode) kind() kind {
	if b == nil || b.rec == nil {
		return kindNone
	}
	return b.rec.kind
}

// each calls fn for the record at b and every one below it.
func (b *baseNode) each(p string, fn func(p string, r *record)) {
	if b == nil {
		return
	}
	if b.rec != nil {
		fn(p, b.rec)
	}
	for name, k := range b.kids {
		k.each(join(p, name), fn)
	}
}

func baseTree(files map[string]*record) *baseNode {
	root := &baseNode{}
	for p, rec := range files {
		n := root
		for _, name := range strings.Split(p, "/") {
			k := n.kids[name]
			if k == nil {
				k = &baseNode{}
				if n.kids == nil {
					n.kids = make(map[string]*baseNode)
				}
				n.kids[name] = k
			}
			n = k
		}
		n.rec = rec
	}
	return root
}

// planner works out the steps of a plan.
type planner struct {
	*run
	sides   [2]*scanned
	steps   []*step
	files   map[string]*record // the state, by path
	base    *baseNode          // the same as a tree
	taken   map[string]bool    // conflict names given out
	deletes [2]int
	same    [2]int   // files that are as they were at the last sync
	dropped []string // paths whose records go
	spared  []string // and these, if the plan is not refused
	renames []*step
	found   map[heldAt]bool // of our files moved aside, by the name without folder

	moved    []moved    // from the state: moves that an earlier run may not have finished
	addMoved []moved    // moves of this plan
	delMoved []moved    // those of moved that are over
	missed   [2][]*item // files that do not get to the other side now, because of an error
	blind    [2]bool    // there is a folder of the last sync that cannot be listed
	unread   bool       // something was left out because it could not be read
	marked   [2]bool    // the folder has the marker of the last sync
}

func (s *Syncer) plan(ctx context.Context) (*Plan, error) {
	r, err := s.start(ctx)
	if err != nil {
		return nil, err
	}
	defer r.end()
	files, journal, moved, err := s.st.load()
	if err != nil {
		return nil, err
	}
	pl := &planner{run: r, files: files, taken: make(map[string]bool), moved: moved}
	for i := range pl.sides {
		if pl.sides[i], err = r.scan(ctx, Side(i)); err != nil {
			return nil, err
		}
	}
	p := &Plan{owner: s, gen: s.gen, roots: r.rootNode}
	if p.marks, err = s.st.loadMarks(); err != nil {
		return nil, err
	}
	for i, sc := range pl.sides {
		p.temps[i] = sc.temps
		p.found[i] = sc.marks
		pl.marked[i] = p.marks[i].fits(sc.marks)
	}
	if err := pl.recovery(journal); err != nil {
		return nil, err
	}
	p.Recovery = len(pl.steps) > 0
	var suspects []suspect
	if !p.Recovery {
		suspects = pl.movedOver() // before cutOff, which forgets some that are gone
	}
	if p.over, p.elsewhere, err = pl.cutOff(journal, p.marks); err != nil {
		return nil, err
	}
	pl.base = baseTree(files)
	if !p.Recovery {
		if err := pl.children("", [2]*item{pl.sides[A].root, pl.sides[B].root}, pl.base, nil); err != nil {
			return nil, err
		}
		if err := pl.moves(); err != nil {
			return nil, err
		}
		p.doubted = pl.unconfirmed(suspects)
		p.Deletes = pl.deletes
		if p.Stop, p.Replaces, err = pl.stop(files); err != nil {
			return nil, err
		}
	}
	pl.order()
	p.steps, p.dropped, p.marked = pl.steps, pl.dropped, pl.marked
	p.addMoved, p.delMoved, p.spared = pl.addMoved, pl.delMoved, pl.spared
	for _, st := range pl.steps {
		if !st.hidden {
			p.Actions = append(p.Actions, st.Action)
		}
	}
	sortProblems(r.skipped)
	sortProblems(r.failed)
	p.Skipped, p.Failed = r.skipped, r.failed
	return p, nil
}

func sortProblems(ps []Problem) {
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].Path != ps[j].Path {
			return ps[i].Path < ps[j].Path
		}
		return ps[i].Side < ps[j].Side
	})
}

// removals are the early ones, by the folder that they are in.
type removals map[heldAt][]*step

func earlyIn(steps []*step) removals {
	in := make(removals)
	for _, st := range steps {
		if st.phase == phaseEarly {
			at := heldAt{st.Side, dirOf(st.Path)}
			in[at] = append(in[at], st)
		}
	}
	return in
}

// below returns what has to go before the folder that st removes.
func (in removals) below(st *step) []*step {
	if st.phase != phaseEarly || st.Op != Rmdir {
		return nil
	}
	return in[heldAt{st.Side, st.Path}]
}

// order sorts the steps into the order they run in: by phase, folders
// before what is in them, but the other way round where things are removed.
// What a step follows comes before it, with everything that it needs.
func (pl *planner) order() {
	sort.SliceStable(pl.steps, func(i, j int) bool {
		a, b := pl.steps[i], pl.steps[j]
		if a.phase != b.phase {
			return a.phase < b.phase
		}
		if a.phase == phaseRename {
			// By depth: below a folder with a new spelling, paths have it.
			if x, y := strings.Count(a.Path, "/"), strings.Count(b.Path, "/"); x != y {
				return x < y
			}
		}
		if a.Path != b.Path && (a.phase == phaseEarly || a.phase == phaseRmdir) {
			return pathLess(b.Path, a.Path)
		}
		return a.Path != b.Path && pathLess(a.Path, b.Path)
	})
	first := slices.IndexFunc(pl.steps, func(st *step) bool { return st.phase >= phaseEarly })
	if first < 0 || !slices.ContainsFunc(pl.steps, func(st *step) bool { return st.follows != nil }) {
		return
	}
	early := pl.steps[first:]
	if i := slices.IndexFunc(early, func(st *step) bool { return st.phase != phaseEarly }); i >= 0 {
		early = early[:i]
	}
	in := earlyIn(early)
	placed := make(map[*step]bool)
	out := slices.Clone(pl.steps[:first])
	for _, st := range out {
		placed[st] = true
	}
	var place func(st *step)
	place = func(st *step) {
		if placed[st] {
			return
		}
		placed[st] = true
		for _, n := range st.needs {
			place(n)
		}
		for _, n := range in.below(st) {
			place(n)
		}
		out = append(out, st)
	}
	// All these copies before the first removal, so that they are flushed
	// together.
	for _, st := range early {
		if st.follows != nil {
			place(st.follows)
		}
	}
	for _, st := range pl.steps[first:] {
		place(st)
	}
	pl.steps = out
}

// pathLess orders paths so that a folder comes right before its contents.
func pathLess(a, b string) bool {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			if a[i] == '/' || b[i] == '/' {
				return a[i] == '/'
			}
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

func (pl *planner) add(st *step, needs ...*step) *step {
	for _, n := range needs {
		if n != nil {
			st.needs = append(st.needs, n)
		}
	}
	pl.steps = append(pl.steps, st)
	return st
}

// remember plans a change of the state alone.
func (pl *planner) remember(files map[string]*record, dep *step) *step {
	return pl.add(&step{phase: phaseRecord, hidden: true, files: files}, dep)
}

// forget plans to drop the records below p, and with self the one at p.
func (pl *planner) forget(p string, b *baseNode, self bool, dep *step) {
	files := make(map[string]*record)
	b.each(p, func(q string, _ *record) {
		if q != p || self {
			files[q] = nil
		}
	})
	if len(files) > 0 {
		pl.remember(files, dep)
	}
}

// drop forgets the records at p and below, before anything else is done.
func (pl *planner) drop(p string, b *baseNode) {
	b.each(p, func(q string, _ *record) {
		pl.dropped = append(pl.dropped, q)
		for _, st := range pl.renames {
			if st.files[q] != nil {
				st.files[q] = nil
			}
		}
	})
}

// child is one path of the merge: the entry on each side and the record,
// under the one name that both sides will have.
type child struct {
	name string
	x    [2]*item
	base *baseNode
	dep  *step // what everything at this path needs
}

// children merges the contents of a folder. Where a side has no folder, its
// item is nil. dep is a step that everything in the folder needs.
func (pl *planner) children(p string, x [2]*item, base *baseNode, dep *step) error {
	list, err := pl.pair(p, x, base, dep)
	if err != nil {
		return err
	}
	for i, c := range list {
		if i%batchFiles == 0 {
			pl.warm(list[i:min(i+batchFiles, len(list))])
		}
		if _, err := pl.merge(join(p, c.name), c.x, c.base, c.dep); err != nil {
			return err
		}
	}
	return nil
}

// warm prepares the files that merge is going to read, or most of them.
func (pl *planner) warm(list []child) {
	var files [2][]string
	for _, c := range list {
		a, b := c.x[A], c.x[B]
		if a == nil || b == nil || a.kind != kindFile || b.kind != kindFile || a.blocked || b.blocked {
			continue
		}
		for i, it := range c.x {
			reads := a.size == b.size
			if c.base.kind() == kindFile {
				reads = it.size == c.base.rec.side[i].size && !pl.settled(Side(i), it, c.base.rec)
			}
			if reads {
				files[i] = append(files[i], it.path)
			}
		}
	}
	for side, list := range files {
		if len(list) > 0 {
			pl.trees[side].warm(pl.ctx, list)
		}
	}
}

// mergeKids is children for a folder that one side lacks. It reports on
// which sides something will be left in it.
func (pl *planner) mergeKids(p string, x [2]*item, base *baseNode, dep *step) (keep [2]bool, err error) {
	list, err := pl.pair(p, x, base, dep)
	if err != nil {
		return keep, err
	}
	for _, c := range list {
		k, err := pl.merge(join(p, c.name), c.x, c.base, c.dep)
		if err != nil {
			return keep, err
		}
		keep[A], keep[B] = keep[A] || k[A], keep[B] || k[B]
	}
	for i, it := range x {
		keep[i] = keep[i] || it != nil && it.ours
	}
	return keep, nil
}

func kidsOf(it *item) map[string]*item {
	if it == nil {
		return nil
	}
	return it.kids
}

// pair matches the entries of a folder on the two sides, by name, or by
// file where a side takes two spellings for one name.
func (pl *planner) pair(p string, x [2]*item, base *baseNode, dep *step) ([]child, error) {
	names := make(map[string]bool)
	for i := range x {
		for n := range kidsOf(x[i]) {
			names[n] = true
		}
	}
	if base != nil {
		for n := range base.kids {
			names[n] = true
		}
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)

	var list []child
	claimed := make(map[string]bool) // names that became part of another child
	block := func(side Side, it *item, err error) {
		it.blocked = true
		if errors.Is(err, ErrNameClash) {
			it.rule = true
			pl.skip(side, it.path, err)
		} else {
			pl.fail(side, it.path, err)
		}
	}
	for _, name := range sorted {
		if claimed[name] {
			continue
		}
		c := child{name: name, base: base.kid(name), dep: dep}
		c.x = [2]*item{kidsOf(x[A])[name], kidsOf(x[B])[name]}
		for i := range c.x {
			side, other := Side(i), Side(i).other()
			if c.x[side] != nil || c.x[other] == nil || x[side] == nil || c.x[other].blocked {
				continue
			}
			// On the other side only, by the listing. Is it really not
			// here?
			mine := c.x[other]
			alias, err := pl.probe(side, x[side], name)
			if cerr := pl.ctx.Err(); cerr != nil {
				return nil, fmt.Errorf("filesync: %w", cerr)
			}
			if err != nil {
				block(other, mine, err)
				break
			}
			if alias == nil {
				break
			}
			// This side has it as alias.name.
			abase := base.kid(alias.name)
			if alias.blocked {
				mine.blocked, mine.rule = true, alias.rule
				break
			}
			if kidsOf(x[other])[alias.name] != nil || claimed[alias.name] || alias.kind != mine.kind {
				block(other, mine, ErrNameClash)
				break
			}
			claimed[alias.name] = true
			if c.base.kind() != kindNone && abase.kind() != kindNone {
				// Records of both spellings, but one file on each side. One
				// was moved aside for a while, and which record is about
				// what is there now cannot be told. Without a record,
				// nothing is deleted or replaced.
				pl.drop(join(p, name), c.base)
				pl.drop(join(p, alias.name), abase)
				c.base, abase = nil, nil
			}
			// Which side changed the spelling? The one that differs from
			// the last sync. Without one, A's spelling wins.
			from, to := side, alias.name // the side to rename, and its old name
			c.name = name
			if c.base.kind() != kindNone || abase.kind() == kindNone && side == A {
				from, to = other, name
				c.name = alias.name
			}
			if abase.kind() != kindNone {
				c.base = abase
			}
			c.x[side] = alias
			if c.base.kind() != kindNone {
				// Where case matters, this need not be the file of the
				// last sync under a new name: there may have been two, and
				// one is deleted.
				mine.other, alias.other = true, true
			}
			ren := c.x[from]
			st := &step{
				Action: Action{Op: Rename, Side: from, Path: join(p, to), NewPath: join(p, c.name)},
				phase:  phaseRename, src: ren, files: map[string]*record{},
			}
			if ren.kind == kindFile {
				st.Size = ren.size
			}
			if c.base.kind() != kindNone {
				c.base.each("", func(rel string, r *record) {
					if r.kind == kindFile {
						// The stamps may be those of other files, so they
						// must not count without a look at the content.
						n := *r
						for i := range n.side {
							n.side[i].doubt()
						}
						r = &n
					}
					rel = strings.TrimPrefix(rel, "/")
					if rel == "" {
						st.files[st.Path], st.files[st.NewPath] = nil, r
					} else {
						st.files[join(st.Path, rel)], st.files[join(st.NewPath, rel)] = nil, r
					}
				})
			}
			c.dep = pl.add(st, dep)
			pl.renames = append(pl.renames, st)
			break
		}
		list = append(list, c)
	}
	// A name can be claimed after it had its turn: it sorts before the
	// spelling on the other side.
	out := list[:0]
	for _, c := range list {
		if claimed[c.name] && c.dep == dep {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

// errBlocked is returned inside merge when a file could not be read; the
// path is then left alone.
var errBlocked = errors.New("blocked")

// errRule is the same for a path that the other side cannot have.
var errRule = errors.New("blocked by a rule")

// merge plans what to do at one path. keep says on which sides something
// will be there afterwards.
func (pl *planner) merge(p string, x [2]*item, base *baseNode, dep *step) (keep [2]bool, err error) {
	keep = [2]bool{x[A] != nil, x[B] != nil}
	for _, it := range x {
		if it != nil && it.blocked {
			for _, it := range x {
				if it != nil && it.rule {
					pl.drop(p, base)
					return keep, nil
				}
			}
			pl.miss(x)
			return keep, nil
		}
	}
	k, err := pl.mergeKinds(p, x, base, dep)
	if err == errRule {
		return keep, nil
	}
	if err == errBlocked {
		pl.miss(x)
		return keep, nil
	}
	return k, err
}

var both = [2]bool{true, true}

func (pl *planner) mergeKinds(p string, x [2]*item, base *baseNode, dep *step) (keep [2]bool, err error) {
	kinds := [2]kind{}
	for i, it := range x {
		if it != nil {
			kinds[i] = it.kind
		}
	}
	switch {
	case kinds[A] == kindNone && kinds[B] == kindNone:
		pl.forget(p, base, true, dep)
		return keep, nil

	case kinds[A] == kindDir && kinds[B] == kindDir:
		if base.kind() != kindDir {
			pl.remember(map[string]*record{p: {kind: kindDir}}, dep)
		}
		return both, pl.children(p, x, base, dep)

	case kinds[A] == kindFile && kinds[B] == kindFile:
		return pl.twoFiles(p, x, base, dep)
	}

	// The sides differ in kind. i has the folder, or the only file.
	i := A
	if kinds[A] == kindNone || kinds[B] == kindDir {
		i = B
	}
	j := i.other()
	if kinds[j] == kindNone && kinds[i] == kindFile {
		return pl.oneFile(p, i, x[i], base, dep)
	}
	alone := [2]*item{} // the folder without its counterpart
	alone[i] = x[i]

	if kinds[j] == kindNone { // a folder on i only
		// A run that was cut off may have records of files in it, and none
		// of the folder.
		known := base.kind() == kindDir || base.kind() == kindNone && base != nil && len(base.kids) > 0
		if !known {
			// It is new.
			if err := pl.canHold(j, p, x[i]); err != nil {
				return keep, err
			}
			mk := pl.mkdir(p, j, x[i], dep)
			return both, pl.children(p, alone, nil, mk)
		}
		// It was deleted on j. What is new or edited in it comes back.
		mark := len(pl.steps)
		kept, err := pl.mergeKids(p, alone, base, dep)
		if err != nil {
			return keep, err
		}
		if kept[j] {
			mk := pl.mkdir(p, j, x[i], dep)
			pl.need(mark, p, j, mk)
			return both, nil
		}
		if kept[i] {
			pl.skip(i, p, ErrNotEmpty)
			keep[i] = true
			return keep, nil
		}
		pl.rmdir(p, i, x[i], phaseRmdir, dep)
		return keep, nil
	}

	// A folder on i, a file on j.
	if base.kind() == kindFile {
		same, err := pl.unchanged(j, x[j], base.rec)
		if err != nil {
			return keep, err
		}
		if same {
			// i replaced the file with a folder.
			del := pl.delete(p, j, x[j], base.rec, phaseEarly, dep)
			pl.deletes[j]++
			mk := pl.mkdir(p, j, x[i], del)
			return both, pl.children(p, alone, nil, mk)
		}
	}
	mark := len(pl.steps)
	kept := both
	if base.kind() == kindDir {
		if kept, err = pl.mergeKids(p, alone, base, dep); err != nil {
			return keep, err
		}
		if !kept[A] && !kept[B] {
			// j replaced the folder with a file.
			for _, st := range pl.steps[mark:] {
				if st.phase >= phaseDelete {
					st.phase = phaseEarly
				}
			}
			rm := pl.rmdir(p, i, x[i], phaseEarly, dep)
			pl.copy(p, i, x[j], rm)
			return both, nil
		}
	}
	// Both changed: the folder keeps the name.
	con := pl.conflict(p, j, x[j], dep)
	pl.copyConflict(con, i, x[j])
	mk := pl.mkdir(p, j, x[i], con)
	if base.kind() == kindDir {
		pl.need(mark, p, j, mk)
		return both, nil
	}
	return both, pl.children(p, alone, nil, mk)
}

// need makes the steps from mark on that put something into the folder p
// on side wait for mk, which makes the folder.
func (pl *planner) need(mark int, p string, side Side, mk *step) {
	for _, st := range pl.steps[mark:] {
		if st != mk && st.Side == side && (st.Op == Copy || st.Op == Mkdir) && !st.hidden && dirOf(st.Path) == p {
			st.needs = append(st.needs, mk)
		}
	}
}

func (pl *planner) twoFiles(p string, x [2]*item, base *baseNode, dep *step) (keep [2]bool, err error) {
	var same [2]bool
	if base.kind() == kindFile {
		for i := range x {
			if same[i], err = pl.unchanged(Side(i), x[i], base.rec); err != nil {
				return both, err
			}
		}
		if same[A] && same[B] {
			pl.refresh(p, x, base.rec, dep)
			return both, nil
		}
	} else {
		pl.forget(p, base, false, dep)
	}
	if x[A].size == x[B].size {
		ha, err := pl.hash(A, x[A])
		if err != nil {
			return both, err
		}
		hb, err := pl.hash(B, x[B])
		if err != nil {
			return both, err
		}
		if ha == hb {
			rec := &record{kind: kindFile, hash: ha}
			for i := range x {
				rec.side[i] = pl.stampOf(x[i])
			}
			pl.remember(map[string]*record{p: rec}, dep).equal = x
			return both, nil
		}
	}
	for i := range x {
		// Without old versions a replaced file is gone. So not if the change
		// may be damage from a power cut.
		if same[i] && (pl.s.opt.KeepOld >= 0 || !base.rec.side[Side(i).other()].unsure) {
			pl.add(&step{
				Action: Action{Op: Replace, Side: Side(i), Path: p, Size: x[Side(i).other()].size},
				phase:  phaseCopy, src: x[Side(i).other()], dst: x[i], base: base.rec.hash,
			}, dep)
			return both, nil
		}
	}
	con := pl.conflict(p, B, x[B], dep)
	pl.copy(p, B, x[A], con)
	pl.copyConflict(con, A, x[B])
	return both, nil
}

// oneFile handles a file on side i with nothing on the other side.
func (pl *planner) oneFile(p string, i Side, it *item, base *baseNode, dep *step) (keep [2]bool, err error) {
	keep[i] = true
	if base.kind() == kindFile && !base.rec.side[i.other()].unsure {
		same, err := pl.unchanged(i, it, base.rec)
		if err != nil {
			return keep, err
		}
		if same {
			pl.delete(p, i, it, base.rec, phaseDelete, dep)
			pl.deletes[i]++
			return [2]bool{}, nil
		}
	}
	if err := pl.canHold(i.other(), p, it); err != nil {
		return keep, err
	}
	pl.forget(p, base, false, dep)
	pl.copy(p, i.other(), it, dep)
	return both, nil
}

// canHold checks that a side can hold the name of p.
func (pl *planner) canHold(side Side, p string, it *item) error {
	if err := pl.trees[side].checkName(p[strings.LastIndexByte(p, '/')+1:]); err != nil {
		pl.skip(side.other(), it.path, err)
		return errRule
	}
	return nil
}

func (pl *planner) copy(p string, to Side, src *item, dep *step) *step {
	return pl.add(&step{
		Action: Action{Op: Copy, Side: to, Path: p, Size: src.size}, phase: phaseCopy, src: src,
	}, dep)
}

func (pl *planner) copyConflict(con *step, to Side, src *item) {
	st := pl.copy(con.NewPath, to, src, con)
	st.after = con
}

func (pl *planner) mkdir(p string, side Side, src *item, dep *step) *step {
	return pl.add(&step{
		Action: Action{Op: Mkdir, Side: side, Path: p}, phase: phaseMkdir, src: src,
		files: map[string]*record{p: {kind: kindDir}},
	}, dep)
}

func (pl *planner) rmdir(p string, side Side, it *item, ph phase, dep *step) *step {
	return pl.add(&step{
		Action: Action{Op: Rmdir, Side: side, Path: p}, phase: ph, dst: it,
		files: map[string]*record{p: nil},
	}, dep)
}

func (pl *planner) delete(p string, side Side, it *item, rec *record, ph phase, dep *step) *step {
	return pl.add(&step{
		Action: Action{Op: Delete, Side: side, Path: p, Size: it.size}, phase: ph, dst: it,
		base: rec.hash, files: map[string]*record{p: nil},
	}, dep)
}

func (pl *planner) conflict(p string, side Side, it *item, dep *step) *step {
	name := ""
	for n := 1; ; n++ {
		name = conflictName(p, pl.now, n)
		if pl.taken[name] {
			continue
		}
		// A record of this path is about a file that is gone. The new one
		// must not be taken for it.
		free := pl.files[name] == nil
		for _, t := range pl.trees {
			if _, err := t.lstat(name); err == nil {
				free = false
			}
		}
		if free {
			break
		}
	}
	pl.taken[name] = true
	return pl.add(&step{
		Action: Action{Op: Conflict, Side: side, Path: p, NewPath: name, Size: it.size}, phase: phaseConflict, src: it,
	}, dep)
}

// maxName is the longest name, in bytes, that every common file system
// takes.
const maxName = 255

// conflictName returns the n-th name to try for a conflict copy of p:
// "a.txt" gives "a (conflict 2026-12-22).txt", then
// "a (conflict 2026-12-22 2).txt".
func conflictName(p string, now time.Time, n int) string {
	dir, name := dirOf(p), p[strings.LastIndexByte(p, '/')+1:]
	stem, ext := name, ""
	if i := strings.LastIndexByte(name, '.'); i > 0 && len(name)-i <= 20 {
		stem, ext = name[:i], name[i:]
	}
	tag := " (conflict " + now.Format("2006-01-02")
	if n > 1 {
		tag += fmt.Sprintf(" %d", n)
	}
	tag += ")"
	if over := len(stem) + len(tag) + len(ext) - maxName; over > 0 {
		cut := max(len(stem)-over, 0)
		for cut > 0 && stem[cut]&0xC0 == 0x80 { // not inside a character
			cut--
		}
		stem = stem[:cut]
	}
	return join(dir, stem+tag+ext)
}

// hash returns the content hash of a file, reading it when needed. If it
// cannot be read, the path is reported and errBlocked returned.
func (pl *planner) hash(side Side, it *item) (digest, error) {
	if it.hash != nil {
		return *it.hash, nil
	}
	pl.progress(Comparing, side, it.path)
	// The time before reading, not after it: a part that was read already
	// may change while the rest is read.
	seen := pl.s.now().UnixNano()
	h, err := pl.readHash(side, it.path, it.node)
	if err != nil {
		if cerr := pl.ctx.Err(); cerr != nil {
			return h, fmt.Errorf("filesync: %w", cerr)
		}
		if errors.Is(err, fs.ErrNotExist) {
			err = ErrChanged
		}
		it.blocked = true
		pl.fail(side, it.path, err)
		return h, errBlocked
	}
	it.hash, it.fresh, it.seen = &h, true, seen
	return h, nil
}

// settled reports whether a file certainly is as at the last sync, by its
// looks alone.
func (pl *planner) settled(side Side, it *item, rec *record) bool {
	st := rec.side[side]
	return st.looksLike(it.node) && st.seen == 0 && !pl.s.opt.Checksum && !it.mayBeOther()
}

// unchanged reports whether a file still has the content of the last sync.
func (pl *planner) unchanged(side Side, it *item, rec *record) (bool, error) {
	st := rec.side[side]
	if it.size != st.size {
		return false, nil
	}
	if pl.settled(side, it, rec) {
		h := rec.hash
		it.hash = &h
		pl.same[side]++
		return true, nil
	}
	h, err := pl.hash(side, it)
	if err != nil || h != rec.hash {
		return false, err
	}
	pl.same[side]++
	return true, nil
}

// stampOf returns the stamp of a file whose hash is known from this run.
func (pl *planner) stampOf(it *item) stamp {
	return newStamp(it.node, time.Unix(0, it.seen))
}

// refresh updates the stamps of a file that did not change, where it was
// read again.
func (pl *planner) refresh(p string, x [2]*item, rec *record, dep *step) {
	n := *rec
	for i, it := range x {
		if !it.fresh {
			continue
		}
		old := rec.side[i]
		n.side[i] = pl.stampOf(it)
		if old.seen >= 0 && old.looksLike(it.node) && it.seen >= old.seen {
			// The file already looked like this at old.seen, so its last
			// clock tick is over once settleAfter has gone by. It takes
			// longer until the system has surely written it to disk.
			n.side[i].seen = old.seen
			wait := settleAfter
			if old.unsure {
				wait = oldEnough
			}
			if it.seen-old.seen >= int64(wait) {
				n.side[i].seen = 0
			}
		}
		n.side[i].unsure = old.unsure && n.side[i].seen != 0
	}
	if n != *rec {
		pl.remember(map[string]*record{p: &n}, dep)
	}
}

// stop checks the rules that stop a sync which would delete or replace too
// much. It also returns how many files each side would have replaced.
func (pl *planner) stop(files map[string]*record) (stop *DeleteError, replaces [2]int, err error) {
	known := 0
	for _, r := range files {
		if r.kind == kindFile {
			known++
		}
	}
	var deletes [2]int // with those of moved files
	for _, st := range pl.steps {
		switch {
		case st.hidden:
		case st.Op == Delete:
			deletes[st.Side]++
		case st.Op == Replace:
			replaces[st.Side]++
		}
	}
	for i, n := range pl.deletes {
		side := Side(i)
		// A folder that is not mounted may hold a few files of its own, even
		// of the same names. So it counts as empty too when no known file is
		// as it was. With one or two files to delete that can be the user.
		if n > 0 && (pl.sides[side.other()].files == 0 || n >= 3 && pl.same[side.other()] == 0) {
			return &DeleteError{Side: side, Emptied: true, Unmarked: !pl.marked[side.other()], Deletes: n, Known: known}, replaces, nil
		}
	}
	for i := range pl.sides {
		if side := Side(i); deletes[side]+replaces[side] > 0 && !pl.marked[side.other()] {
			return &DeleteError{Side: side, Unmarked: true, Deletes: deletes[side], Replaces: replaces[side], Known: known}, replaces, nil
		}
	}
	limit := pl.s.opt.MaxDeletes
	switch {
	case limit < 0:
		limit = math.MaxInt
	case limit == 0:
		limit = min(max(known/10, 10), 100)
	}
	for i, n := range pl.deletes {
		if n > limit {
			return &DeleteError{Side: Side(i), Deletes: n, Known: known, Limit: limit}, replaces, nil
		}
	}
	limit = pl.s.opt.MaxReplaces
	switch {
	case limit < 0:
		limit = math.MaxInt
	case limit == 0:
		limit = max(known/2, 20)
	}
	for i, n := range replaces {
		if n <= limit {
			continue
		}
		if n, err = pl.overwritten(Side(i)); err != nil {
			return nil, replaces, err
		}
		if n > limit {
			return &DeleteError{Side: Side(i), Replaces: n, Known: known, Limit: limit}, replaces, nil
		}
	}
	return nil, replaces, nil
}

// overwritten returns how many files on a side are replaced and do not come
// back under another name, as those in a row of log files do.
func (pl *planner) overwritten(side Side) (int, error) {
	sizes := make(map[int64]bool)
	var list []*step
	for _, st := range pl.steps {
		if st.Op == Replace && st.Side == side && !st.hidden {
			list = append(list, st)
			sizes[st.dst.size] = true
		}
	}
	found, _, err := pl.arrivals(side, sizes)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, st := range list {
		if len(found[st.base]) == 0 {
			n++
		}
	}
	return n, nil
}
