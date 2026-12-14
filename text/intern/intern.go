// Package intern interns strings as small integers. It is not the Atom
// feed format (RFC 4287); it was named text/atom before v2.0.0. Parsers use
// it to turn names (tags, attributes, properties, identifiers) into Atoms
// that compare with == and index arrays, with no allocation when a name is
// already known.
//
// A Table can be seeded with a fixed list of names so that their atoms are
// stable constants (see NewTable), and grows as new names are interned.
// For canonical strings without integer ids, the standard library's
// unique package is the simpler choice.
//
// # Quick start
//
//	t := atom.NewTable("div", "span")
//	div := t.Lookup("div")     // fixed atom, stable across runs
//	x := t.Intern("my-widget") // grows the table
//	fmt.Println(t.String(x))   // my-widget
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package intern

import "sync"

// Atom identifies an interned string. The zero Atom is never assigned and
// stands for "no atom".
type Atom uint32

// Table maps strings to Atoms. It is safe for concurrent use.
type Table struct {
	mu   sync.RWMutex
	ids  map[string]Atom
	strs []string // strs[a] is the string of Atom a; strs[0] is ""
	nfix int      // atoms 1..nfix came from NewTable
}

// NewTable returns a table whose first atoms are fixed: names[i] gets
// Atom(i+1). A duplicate name still occupies its own number (keeping the
// numbering aligned with names) but Lookup returns the first atom for it; the
// later atom's String is the name and nothing else resolves to it.
func NewTable(names ...string) *Table {
	t := &Table{ids: make(map[string]Atom, len(names)), strs: make([]string, 1, len(names)+1)}
	for _, n := range names {
		if _, ok := t.ids[n]; ok {
			t.strs = append(t.strs, n) // keep numbering aligned with names
			continue
		}
		a := Atom(len(t.strs))
		t.ids[n] = a
		t.strs = append(t.strs, n)
	}
	t.nfix = len(t.strs) - 1
	return t
}

// Lookup returns the atom for s, or 0 if s has not been interned.
func (t *Table) Lookup(s string) Atom {
	t.mu.RLock()
	a := t.ids[s]
	t.mu.RUnlock()
	return a
}

// LookupBytes is Lookup for a byte slice; it does not allocate.
func (t *Table) LookupBytes(b []byte) Atom {
	t.mu.RLock()
	a := t.ids[string(b)]
	t.mu.RUnlock()
	return a
}

// Intern returns the atom for s, adding it if needed.
func (t *Table) Intern(s string) Atom {
	if a := t.Lookup(s); a != 0 {
		return a
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if a, ok := t.ids[s]; ok {
		return a
	}
	if t.ids == nil {
		t.ids = map[string]Atom{}
		t.strs = []string{""}
	}
	a := Atom(len(t.strs))
	t.ids[s] = a
	t.strs = append(t.strs, s)
	return a
}

// InternBytes is Intern for a byte slice. It allocates only when b is new.
func (t *Table) InternBytes(b []byte) Atom {
	if a := t.LookupBytes(b); a != 0 {
		return a
	}
	return t.Intern(string(b))
}

// String returns the string of a, or "" for 0 or an unknown atom.
func (t *Table) String(a Atom) string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if int(a) >= len(t.strs) {
		return ""
	}
	return t.strs[a]
}

// Len returns the number of atoms assigned.
func (t *Table) Len() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if len(t.strs) == 0 {
		return 0
	}
	return len(t.strs) - 1
}

// IsFixed reports whether a was assigned by NewTable.
func (t *Table) IsFixed(a Atom) bool { return a != 0 && int(a) <= t.nfix }
