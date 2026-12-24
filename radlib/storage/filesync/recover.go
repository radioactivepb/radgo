package filesync

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"
)

// heldAt names a file or folder of ours on disk.
type heldAt struct {
	side Side
	path string
}

// recovery plans what to do about files that an interrupted sync moved
// aside. Such a file may be the only copy of something the user saved while
// that sync ran, so it goes back to its place. The next plan then deals with
// it like any other file.
//
// It leaves out what the last Apply could not put back. Instead it blocks
// the paths of those files, so that the plan can go on with the others.
func (pl *planner) recovery(journal []aside) error {
	type key struct {
		side Side
		name string
	}
	entries := make(map[key]*aside, len(journal))
	for i := range journal {
		a := &journal[i]
		entries[key{a.side, path.Base(a.held)}] = a
	}
	pl.found = make(map[heldAt]bool)
	for i, sc := range pl.sides {
		for _, held := range sc.held {
			side := Side(i)
			pl.found[heldAt{side, path.Base(held)}] = true
			a := entries[key{side, path.Base(held)}]
			// Its folder may have been renamed since.
			to := join(dirOf(held), "recovered")
			if a != nil {
				to = join(dirOf(held), path.Base(a.path))
			}
			if err := pl.s.stuck[heldAt{side, held}]; err != nil {
				pl.fail(side, held, err)
				if a != nil {
					sc.block(to)
				}
				continue
			}
			n, err := pl.trees[side].lstat(held)
			if err != nil {
				pl.fail(side, held, err)
				if a != nil {
					sc.block(to)
				} else if d := dirOf(held); d != "" {
					sc.block(d)
				}
				continue
			}
			st := &step{phase: phaseRename, src: &item{node: n, path: held}}
			st.Action = Action{Op: Restore, Side: side, Path: to}
			if n.kind == kindFile {
				st.Size = n.size
			}
			if a != nil && a.kind == n.kind {
				st.restore = a
			}
			pl.add(st)
		}
	}
	return pl.writtenLate()
}

// cutOff finds the files that an interrupted run removed or replaced, without
// having noted it. A user may have brought the old one back on the other side
// since: that one then looks as it did at the last sync, and what the run did
// looks like the doing of this side's user. So the record goes, and nothing is
// deleted or replaced for what is there now.
//
// It returns the entries of the journal that are of no more use. Those of a
// folder without its marker are about another drive. They stay until that
// folder is taken for the right one, see marker.end: after that, a file of its
// own can have the same path and content.
func (pl *planner) cutOff(journal []aside, marks [2]mark) (over, elsewhere []aside, err error) {
	for _, a := range journal {
		if pl.found[heldAt{a.side, path.Base(a.held)}] {
			continue // perhaps in a folder that was renamed
		}
		if !pl.marked[a.side] {
			elsewhere = append(elsewhere, a)
			continue
		}
		// If the step was noted, the record is about the new version.
		rec := pl.files[a.path]
		if a.hash == (digest{}) || rec == nil || rec.kind != kindFile || rec.hash != a.hash || marks[a.side].cur == "" {
			over = append(over, a)
			continue
		}
		there, err := pl.hasStill(a.side, a.path, rec)
		if err == errBlocked {
			continue // the next run may know
		}
		if err != nil {
			return nil, nil, err
		}
		if !there {
			delete(pl.files, a.path)
			pl.spared = append(pl.spared, a.path)
		}
		over = append(over, a)
	}
	return over, elsewhere, nil
}

// hasStill reports whether a side has the file of a record at p, by any
// spelling.
func (pl *planner) hasStill(side Side, p string, rec *record) (bool, error) {
	it, blocked := pl.sides[side].find(p)
	if blocked {
		return false, errBlocked
	}
	if it == nil {
		for d := dirOf(p); d != ""; d = dirOf(d) {
			if up, _ := pl.sides[side].find(d); up != nil && up.kind != kindDir {
				return false, nil
			}
		}
		n, err := pl.trees[side].lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, errBlocked
		}
		it = &item{node: n, path: p}
	}
	st := rec.side[side]
	if it.kind != kindFile || it.size != st.size {
		return false, nil
	}
	// Without file numbers, one that the killed run put there may look the same.
	if st.id != 0 && st.looksLike(it.node) {
		return true, nil
	}
	h, err := pl.hash(side, it)
	return h == rec.hash, err
}

// block marks the path p as not to be touched, whether it is there or not.
func (s *scanned) block(p string) {
	it := s.root
	for _, name := range strings.Split(p, "/") {
		k := it.kids[name]
		if k == nil {
			if it.kids == nil {
				return // not listed, so blocked itself
			}
			k = &item{node: node{name: name}, path: join(it.path, name), parent: it}
			it.kids[name] = k
		}
		it = k
	}
	it.blocked = true
}

// watchOld is how long old versions are watched for late changes.
const watchOld = 24 * time.Hour

// writtenLate looks at the old versions of the last day. A program that had
// a file open while it was replaced or deleted goes on writing to the old
// version. What it wrote comes back as a conflict copy.
func (pl *planner) writtenLate() error {
	list, err := pl.s.st.loadKept()
	if err != nil {
		return err
	}
	for i := range list {
		k := &list[i]
		if age := pl.now.Sub(time.Unix(0, k.when)); age > watchOld || age < -watchOld || !oldPath(k.path) {
			continue
		}
		n, err := pl.trees[k.side].lstat(k.path)
		if err != nil || n.kind != kindFile || n.size == k.size && n.mtime == k.mtime {
			continue
		}
		if err := pl.s.stuck[heldAt{k.side, k.path}]; err != nil {
			pl.fail(k.side, k.path, err)
			continue
		}
		h, err := pl.readHash(k.side, k.path, n)
		if cerr := pl.ctx.Err(); cerr != nil {
			return fmt.Errorf("filesync: %w", cerr)
		}
		if err != nil || h == k.hash {
			continue // still being written to, or only its time is new
		}
		p := k.path[len(oldName)+1:]
		pl.add(&step{
			Action: Action{Op: Restore, Side: k.side, Path: p[strings.IndexByte(p, '/')+1:], Size: n.size},
			phase:  phaseRename, src: &item{node: n, path: k.path}, kept: k,
		})
	}
	return nil
}

// superseded reports whether what st is to put back is an old version, and
// the new one was in place and recorded. If that is not there any more, the
// user removed it. The old version must not take its place: it would pass
// for an edit.
func (x *executor) superseded(st *step) (bool, error) {
	if st.src.kind != kindFile || st.restore.hash == (digest{}) {
		return false, nil
	}
	rec, err := x.recorded(st.Path)
	if err != nil || rec == nil || rec.kind != kindFile || rec.hash == st.restore.hash {
		return false, err
	}
	h, err := x.readHash(st.Side, st.src.path, st.src.node)
	return h == st.restore.hash, err
}

// forgetHeld drops the record of st's file if it is about the file that st is
// to put back, which has the content hash h, while another file has the name
// by now. That one may be the user's. With the record it would pass for the
// file of the last sync, and be deleted if the other side has none.
//
// The state is written at once: after a power cut there may be no trace of
// the file moved aside.
//
// What is aside may also be a new version that was on its way in. Then n,
// what has the name, still is the file of the last sync.
func (x *executor) forgetHeld(st *step, h digest, n node) error {
	p := st.Path
	rec, err := x.recorded(p)
	if err == nil && rec == nil {
		p = st.restore.path // the state has the folder's old name or spelling
		rec, err = x.recorded(p)
	}
	if err != nil || rec == nil || rec.kind != kindFile || rec.hash != h && rec.hash != st.restore.hash {
		return err
	}
	if h != rec.hash && n.kind == kindFile && rec.side[st.Side].looksLike(n) {
		return nil
	}
	x.remember(p, nil)
	return x.commit()
}

// restore puts back what an interrupted sync moved aside: under its old
// name if that is free. Otherwise the new version is in place already, and
// the file is kept as an old version if it is the one that was replaced,
// or as a conflict copy if it is anything else.
func (x *executor) restore(st *step) error {
	t, held := x.trees[st.Side], st.src.path
	if st.kept != nil {
		// Its folder may be gone by now.
		dir := dirOf(st.Path)
		for dir != "" {
			if n, err := t.lstat(dir); err == nil && n.kind == kindDir {
				break
			}
			dir = dirOf(dir)
		}
		name, err := x.toConflictName(st.Side, held, join(dir, path.Base(st.Path)))
		if err == nil {
			st.NewPath = name
			x.dirty(st.Side, dirOf(held))
		}
		return err
	}
	x.dirty(st.Side, dirOf(st.Path))
	n, err := t.lstat(st.Path)
	if errors.Is(err, fs.ErrNotExist) && st.restore != nil {
		if old, err := x.superseded(st); err != nil {
			return err
		} else if old {
			return x.keepOld(st.Side, held, st.Path, st.restore.hash, st.src.node)
		}
		err = t.move(held, st.Path)
		if err == nil {
			x.doubt(st.Side, st.Path)
			return nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if st.restore != nil && st.src.kind == kindFile {
		h, err := x.readHash(st.Side, held, st.src.node)
		if err != nil {
			return err
		}
		if err := x.forgetHeld(st, h, n); err != nil {
			return err
		}
		known := h == st.restore.hash
		for i := range x.trees {
			if known {
				break
			}
			// It may also be the new version, moved aside just before it
			// was to go in.
			n, err := x.trees[i].lstat(st.Path)
			if err != nil || n.kind != kindFile || n.size != st.src.size {
				continue
			}
			c, err := x.readHash(Side(i), st.Path, n)
			known = err == nil && c == h
		}
		if known {
			return x.keepOld(st.Side, held, st.Path, h, st.src.node)
		}
	}
	name, err := x.toConflictName(st.Side, held, st.Path)
	if err == nil {
		st.NewPath = name
	}
	return err
}
