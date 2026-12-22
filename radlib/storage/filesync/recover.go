package filesync

import (
	"errors"
	"io/fs"
	"path"
)

// recovery plans what to do about files that an interrupted sync moved
// aside. Such a file may be the only copy of something the user saved while
// that sync ran, so it goes back to its place. The next plan then deals with
// it like any other file.
func (pl *planner) recovery(journal []aside) {
	type key struct {
		side Side
		name string
	}
	entries := make(map[key]*aside, len(journal))
	for i := range journal {
		a := &journal[i]
		entries[key{a.side, path.Base(a.held)}] = a
	}
	for i, sc := range pl.sides {
		for _, held := range sc.held {
			side := Side(i)
			n, err := pl.trees[side].lstat(held)
			if err != nil {
				pl.fail(side, held, err)
				continue
			}
			st := &step{phase: phaseRename, src: &item{node: n, path: held}}
			st.Action = Action{Op: Restore, Side: side}
			if n.kind == kindFile {
				st.Size = n.size
			}
			if a := entries[key{side, path.Base(held)}]; a != nil && a.kind == n.kind {
				// Its folder may have been renamed since.
				st.Path = join(dirOf(held), path.Base(a.path))
				st.restore = a
			} else {
				st.Path = join(dirOf(held), "recovered")
			}
			pl.add(st)
		}
	}
}

// restore puts back what an interrupted sync moved aside: under its old
// name if that is free. Otherwise the new version is in place already, and
// the file is kept as an old version if it is the one that was replaced,
// or as a conflict copy if it is anything else.
func (x *executor) restore(st *step) error {
	t, held := x.trees[st.Side], st.src.path
	x.dirty(st.Side, dirOf(st.Path))
	_, err := t.lstat(st.Path)
	if errors.Is(err, fs.ErrNotExist) && st.restore != nil {
		err = t.move(held, st.Path)
		if err == nil {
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
			return x.keepOld(st.Side, held, st.Path)
		}
	}
	name, err := x.toConflictName(st.Side, held, st.Path)
	if err == nil {
		st.NewPath = name
	}
	return err
}
