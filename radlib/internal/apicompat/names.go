package main

// This file is the part of the check that goes by single names: the marks
// that take a name of a Stable package out of the promise, and the new
// names that have none and must be accepted.

import "strings"

// treeNames is what one tree says about its names, over all platforms.
type treeNames struct {
	stable, experimental map[string]bool // packages, by import path
	names                map[nameKey]*nameInfo
}

type nameKey struct{ pkg, ident string }

type nameInfo struct {
	marked    bool // on every platform that has the name
	elsewhere bool // on every platform: listed under another name too
}

func newTreeNames() *treeNames {
	return &treeNames{stable: map[string]bool{}, experimental: map[string]bool{}, names: map[nameKey]*nameInfo{}}
}

// add merges one platform's API into t.
func (t *treeNames) add(apis map[string]*pkgAPI) {
	for path, a := range apis {
		t.stable[path] = t.stable[path] || a.Stable
		t.experimental[path] = t.experimental[path] || a.Experimental
		for ident, o := range a.Objs {
			k := nameKey{path, ident}
			if i := t.names[k]; i != nil {
				i.marked = i.marked && o.Marked
				i.elsewhere = i.elsewhere && o.Elsewhere
			} else {
				t.names[k] = &nameInfo{marked: o.Marked, elsewhere: o.Elsewhere}
			}
		}
	}
}

func (t *treeNames) marked(pkg, ident string) bool {
	i := t.names[nameKey{pkg, ident}]
	return i != nil && i.marked
}

// parent returns the type name of "Type.Member", or "".
func parent(ident string) string {
	t, _, ok := strings.Cut(ident, ".")
	if !ok {
		return ""
	}
	return t
}

// markedBefore reports whether the break c is of a name that the old tree
// had marked, which the promise never covered. An interface that gained a
// method is judged by the interface's own mark: a marked method still
// breaks those who implement a promised interface.
func markedBefore(old *treeNames, c *Change) bool {
	ident := c.Ident
	if c.Kind == KindMethodAdded {
		ident = parent(ident)
	}
	return old.marked(c.Package, ident)
}

// isNewName reports whether the addition c brings a name without a mark
// into a Stable package.
func isNewName(old, new *treeNames, c *Change) bool {
	if !new.stable[c.Package] {
		return false
	}
	switch c.Kind {
	case KindPackageAdded:
		return true
	case KindAdded, KindSealedMethodAdded:
		k := nameKey{c.Package, c.Ident}
		n := new.names[k]
		return old.names[k] == nil && n != nil && !n.marked && !n.elsewhere
	}
	return false
}

// statusChanges lists the names and packages whose status differs between
// the trees: those the promise was withdrawn from (a break) and those that
// joined it (for the count).
func statusChanges(old, new *treeNames, plats []string) []Change {
	var out []Change
	emit := func(pkg, ident, kind string, compatible bool, msg string) {
		out = append(out, Change{Package: pkg, Ident: ident, Kind: kind, Compatible: compatible, Message: msg, Platforms: plats})
	}
	for pkg := range old.stable {
		if old.stable[pkg] && !old.experimental[pkg] && new.experimental[pkg] {
			emit(pkg, "-", KindDemoted, false, "package became Experimental")
		}
	}
	for k, o := range old.names {
		n := new.names[k]
		if n == nil || !old.stable[k.pkg] || !new.stable[k.pkg] || o.marked == n.marked {
			continue
		}
		// A type says it for its members.
		if p := parent(k.ident); p != "" {
			op, np := old.names[nameKey{k.pkg, p}], new.names[nameKey{k.pkg, p}]
			if op != nil && np != nil && op.marked == o.marked && np.marked == n.marked {
				continue
			}
		}
		if n.marked {
			emit(k.pkg, k.ident, KindDemoted, false, "became Experimental: it was released without a mark")
		} else {
			emit(k.pkg, k.ident, KindGraduated, true, "lost its mark and is now inside the promise")
		}
	}
	return out
}
