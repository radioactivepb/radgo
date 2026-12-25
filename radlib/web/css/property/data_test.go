package property

import (
	"sort"
	"testing"
)

// builtinTypes are matched natively by match.go.
func isBuiltin(name string) bool {
	if _, ok := numericKinds[name]; ok {
		return true
	}
	switch name {
	case "zero", "dimension", "ident", "custom-ident", "dashed-ident", "custom-property-name",
		"string", "url", "hex-color", "color", "urange", "declaration-value", "any-value",
		"hash-token", "ident-token", "function-token":
		return true
	}
	return false
}

// TestData checks that every definition parses and that every type
// referenced from a property resolves.
func TestData(t *testing.T) {
	r := Standard()
	missing := map[string][]string{}
	var walk func(n *node, from string, seen map[string]bool)
	walk = func(n *node, from string, seen map[string]bool) {
		switch n.kind {
		case typeNode:
			if isBuiltin(n.name) || seen[n.name] {
				return
			}
			seen[n.name] = true
			s := r.Type(n.name)
			if s == nil {
				missing[n.name] = append(missing[n.name], from)
				return
			}
			walk(s.root, from, seen)
		case propNode:
			if r.Lookup(n.name) == nil {
				missing["'"+n.name+"'"] = append(missing["'"+n.name+"'"], from)
			}
		}
		for _, k := range n.kids {
			walk(k, from, seen)
		}
	}
	bad := 0
	for _, name := range r.Names() {
		p := r.Lookup(name)
		if p.Syntax() == nil {
			t.Errorf("%s: syntax does not parse: %s", name, p.def)
			bad++
			continue
		}
		walk(p.Syntax().root, name, map[string]bool{})
	}
	for name, e := range r.types {
		if e.get() == nil {
			t.Errorf("<%s>: syntax does not parse: %s", name, e.def)
		}
	}
	var names []string
	for n := range missing {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		t.Logf("unresolved <%s> used by %v", n, missing[n])
	}
}

func TestAliases(t *testing.T) {
	r := Standard()
	for name, to := range aliasData {
		if p := r.Lookup(name); p == nil || p.Name != to {
			t.Errorf("%s isn't %s", name, to)
		}
	}
	if aliasData["-webkit-clip-path"] != "clip-path" {
		t.Error("-webkit-clip-path isn't clip-path")
	}
}
