package filesync

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"git.radon.win/radon/radgo/radlib/unicode/norm"
)

// item is one path as found on one side.
type item struct {
	node
	path string // where it is now; its folder may have another spelling than in the plan
	// blocked means hands off: a link, something unreadable, ignored. The
	// other side's path of that name is left alone too, with everything
	// below it.
	blocked bool
	// rule means that it is blocked for what it is, not for an error. Then
	// its records are dropped: whatever happens to it while it is not
	// synced, it must not look like a deletion once it is synced again.
	rule bool
	// ours means that a folder holds files of this or another sync, which
	// keep it from being removed.
	ours bool
	kids map[string]*item // of a folder

	// other means that the record at this path may be that of another file
	// or folder, so its stamps prove nothing here or below.
	other bool

	hash   *digest // the content, once read
	fresh  bool    // hash was read in this run, at seen
	seen   int64
	parent *item
}

func (it *item) mayBeOther() bool {
	for ; it != nil; it = it.parent {
		if it.other {
			return true
		}
	}
	return false
}

// scanned is one side's whole tree.
type scanned struct {
	root  *item
	files int      // files that take part in the sync
	temps []string // our unfinished copies
	held  []string // our files and folders moved aside
	marks []string // our markers, less the name's first part
}

// scan lists one side.
func (r *run) scan(ctx context.Context, side Side) (*scanned, error) {
	t := r.trees[side]
	out := &scanned{root: &item{node: node{kind: kindDir}}}
	type job struct {
		it    *item
		depth int
	}
	mine := t.sidecars()
	noSidecars := mine || r.trees[side.other()].sidecars()
	entries := 0
	todo := []job{{out.root, 0}}
	for len(todo) > 0 {
		j := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("filesync: %w", err)
		}
		if j.depth > maxDepth {
			return nil, fmt.Errorf("%w: folders of %v are nested more than %d deep", ErrTooLarge, side, maxDepth)
		}
		r.progress(Scanning, side, j.it.path)
		list, err := t.list(j.it.path)
		if err != nil {
			if j.it == out.root {
				return nil, fmt.Errorf("filesync: folder %v: %w", side, err)
			}
			if errors.Is(err, fs.ErrNotExist) {
				err = ErrChanged
			}
			j.it.blocked, j.it.err = true, err
			r.fail(side, j.it.path, err)
			continue
		}
		j.it.kids = make(map[string]*item, len(list))
		names := make(map[string]bool) // such drives rarely tell case apart
		if mine {
			for _, n := range list {
				names[strings.ToLower(n.name)] = true
			}
		}
		for _, n := range list {
			p := join(j.it.path, n.name)
			owner, sidecar := strings.CutPrefix(n.name, "._")
			if mine && sidecar && n.kind != kindDir && (names[strings.ToLower(owner)] || owner == ".") {
				continue // "._." is for the drive's top folder
			}
			if rest, ours := strings.CutPrefix(owner, reserved+r.s.st.pair+"-"); mine && sidecar && ours && n.kind == kindFile &&
				(strings.HasPrefix(rest, "t") || strings.HasPrefix(rest, "h") || strings.HasPrefix(rest, "m")) {
				// macOS did not take it along when the file got its name. It
				// holds no content, and it would stay for ever.
				out.temps = append(out.temps, p)
				continue
			}
			if isMarkFile(n) {
				// That of another pair does not matter here. Below the top it
				// comes from a folder that was copied to there, as a rule, and
				// goes with it: see executor.rmdir.
				if pair, id, ok := cutMark(n.name); ok && pair == r.s.st.pair && j.it == out.root {
					out.marks = append(out.marks, id)
				}
				continue
			}
			if entries++; entries > r.s.opt.MaxEntries {
				return nil, fmt.Errorf("%w: %v holds more than %d files and folders", ErrTooLarge, side, r.s.opt.MaxEntries)
			}
			if isReserved(n.name) {
				switch rest, ours := strings.CutPrefix(n.name, reserved+r.s.st.pair+"-"); {
				case ours && strings.HasPrefix(rest, "t") && n.kind == kindFile:
					out.temps = append(out.temps, p)
				case ours && strings.HasPrefix(rest, "h"):
					j.it.ours = true
					out.held = append(out.held, p)
				case n.name == oldName:
					j.it.ours = true
				default:
					j.it.ours = true
					err := ErrLeftover
					if i := strings.LastIndex(n.name, "-h"); i > 0 {
						err = fmt.Errorf("%w; it may hold a version that is nowhere else", ErrLeftover)
					}
					r.skip(side, p, err)
				}
				continue
			}
			it := &item{node: n, path: p, parent: j.it}
			j.it.kids[n.name] = it
			if r.s.opt.Ignore.Match(p, n.kind == kindDir) {
				it.blocked, it.rule = true, true
				continue
			}
			if noSidecars && sidecar {
				// A copy of it would become part of the file x.
				it.blocked, it.rule = true, true
				r.skip(side, p, fmt.Errorf("%w: macOS uses such names for its own files on this drive", ErrName))
				continue
			}
			switch n.kind {
			case kindFile:
				out.files++
			case kindDir:
				if t.same(n, r.rootNode[side.other()]) {
					return nil, fmt.Errorf("%w: %s in folder %v is the other folder", ErrOverlap, p, side)
				}
				todo = append(todo, job{it, j.depth + 1})
			case kindLink:
				it.blocked, it.rule = true, true
				r.skip(side, p, ErrLink)
			case kindSpecial:
				it.blocked, it.rule = true, true
				r.skip(side, p, ErrSpecial)
			default: // gone since it was listed, or unreadable
				it.blocked = true
				if err := t.checkName(n.name); err != nil && !isHeld(n.err) {
					// Windows lists files named "aux" or "a." that other
					// systems or programs made, but does not open them.
					it.rule = true
					r.skip(side, p, err)
				} else if n.err != nil && !errors.Is(n.err, fs.ErrNotExist) {
					r.fail(side, p, n.err)
				} else {
					r.fail(side, p, ErrChanged)
				}
			}
		}
	}
	return out, nil
}

// at returns what is at p, or nil, and whether p is hidden because something
// cannot be read. Unlike find, it sees what is left alone by rule: a link at
// p says that the file is gone.
func (s *scanned) at(p string) (it *item, hidden bool) {
	it = s.root
	for more := true; more && it != nil; {
		if it.blocked && !it.rule {
			return nil, true
		}
		var name string
		name, p, more = strings.Cut(p, "/")
		it = it.kids[name]
	}
	if it != nil && it.blocked && !it.rule {
		return nil, true
	}
	return it, false
}

// probe finds out what a name that is not in side's listing of dir is on
// that side: nothing (nil, nil), or another spelling of a listed entry,
// which the file system takes for the same name.
func (r *run) probe(side Side, dir *item, name string) (*item, error) {
	t := r.trees[side]
	n, err := t.lstat(join(dir.path, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, k := range dir.kids {
		if !t.same(n, k.node) {
			if ok, err := r.respells(side, dir.path, k.node, n); err != nil {
				return nil, err
			} else if ok {
				return k, nil
			}
			continue
		}
		// The same file: another spelling, or a hard link made since the
		// folder was listed. Only the listing can tell.
		list, err := t.list(dir.path)
		if err != nil {
			return nil, err
		}
		for _, e := range list {
			if e.name == name {
				return nil, ErrChanged
			}
		}
		if isShortName(name) && !strings.EqualFold(name, k.name) {
			return nil, ErrNameClash
		}
		return k, nil
	}
	return nil, ErrChanged
}

// respells reports whether n, which lstat found in the folder dir, is the
// listed entry k under another spelling of its name. It is for file systems
// where tree.same cannot tell: some FUSE drivers, such as that for exFAT, give
// each spelling a file number of its own.
func (r *run) respells(side Side, dir string, k, n node) (bool, error) {
	if !n.loose || !k.loose || !sameName(k.name, n.name) || !n.sameStamp(k) {
		return false, nil
	}
	list, err := r.trees[side].list(dir)
	if err != nil {
		return false, err
	}
	// What is there, but not in the list, is there by another name.
	there := false
	for _, e := range list {
		if e.name == n.name {
			return false, nil
		}
		there = there || e.name == k.name
	}
	return there, nil
}

// sameName reports whether two names differ only in upper and lower case or
// in how accents are written.
func sameName(a, b string) bool {
	return strings.EqualFold(norm.NFC.String(a), norm.NFC.String(b))
}
