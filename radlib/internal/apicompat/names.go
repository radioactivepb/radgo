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
	marked      bool             // on every platform that has the name
	block       bool             // on one of them, by the head of its block
	implemented bool             // a method of an interface others can implement
	via         map[nameKey]bool // where a promoted or aliased name is listed itself
	direct      bool             // on one platform it is declared here
}

func newTreeNames() *treeNames {
	return &treeNames{stable: map[string]bool{}, experimental: map[string]bool{}, names: map[nameKey]*nameInfo{}}
}

// add merges one platform's API into t. A package is experimental when it
// is so on every platform that has it: a stray line in one file must not
// take a package out of the promise.
func (t *treeNames) add(apis map[string]*pkgAPI) {
	for path, a := range apis {
		t.stable[path] = t.stable[path] || a.Stable
		if exp, seen := t.experimental[path]; !seen || exp {
			t.experimental[path] = a.Experimental
		}
		for ident, o := range a.Objs {
			k := nameKey{path, ident}
			i := t.names[k]
			if i == nil {
				i = &nameInfo{marked: true, via: map[nameKey]bool{}}
				t.names[k] = i
			}
			i.marked = i.marked && o.Marked
			i.block = i.block || o.Block
			i.direct = i.direct || o.Direct
			if p := a.Objs[o.Parent]; o.Kind == kIMethod && p != nil && !p.Sealed {
				i.implemented = true
			}
			for _, v := range o.Via {
				i.via[v] = true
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
// method, or changed one, is judged by the interface's own mark: a marked
// method still breaks those who implement a promised interface. Removing a
// marked method only breaks its callers, who took the risk.
func markedBefore(old *treeNames, c *Change) bool {
	ident := c.Ident
	if i := old.names[nameKey{c.Package, ident}]; c.Kind == KindMethodAdded || c.Kind != KindRemoved && i != nil && i.implemented {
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
		return old.names[k] == nil && n != nil && !n.marked && !reportedElsewhere(old, new, n)
	}
	return false
}

// reportedElsewhere reports whether the promoted or aliased name n is new
// together with the declaration it comes from, which is then the one to
// accept.
func reportedElsewhere(old, new *treeNames, n *nameInfo) bool {
	if n.direct {
		return false
	}
	for v := range n.via {
		if d := new.names[v]; old.names[v] == nil && d != nil && !d.marked {
			return true
		}
	}
	return false
}

// addedMarked returns the addition c as the new tree has it when it brings
// a marked name into a Stable package, or nil.
func addedMarked(old, new *treeNames, c *Change) *nameInfo {
	k := nameKey{c.Package, c.Ident}
	n := new.names[k]
	if (c.Kind == KindAdded || c.Kind == KindSealedMethodAdded) && new.stable[c.Package] && old.names[k] == nil && n != nil && n.marked {
		return n
	}
	return nil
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
	for pkg, exp := range old.experimental {
		if exp && new.stable[pkg] && !new.experimental[pkg] {
			emit(pkg, "-", KindGraduated, true, "package became Stable: all its unmarked names are now inside the promise")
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
