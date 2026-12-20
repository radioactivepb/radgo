package widget

import "testing"

// #334: Replace (replaceKeep) must not change ReadOnly while it runs
// OnChange (0.2.x has no ReadOnly getter: the test reads ed.readOnly).
func TestReplaceKeepReadOnlyDuringOnChange(t *testing.T) {
	f := NewTextField("")
	f.SetReadOnly(true)
	seen := true
	f.OnChange = func(string) { seen = f.ed.readOnly }
	f.Replace(0, 0, "x")
	if !seen {
		t.Errorf("readOnly inside OnChange during Replace on a read-only field = false")
	}
	if f.Text() != "x" {
		t.Errorf("Replace on a read-only field: text %q, want %q", f.Text(), "x")
	}
	// The program-edit flag must not outlive the Replace: a user edit on the
	// still read-only field is refused.
	f.ed.insert("z", kindType)
	if f.Text() != "x" {
		t.Errorf("user edit after Replace on a read-only field: text %q, want %q", f.Text(), "x")
	}
	g := NewTextArea()
	g.OnChange = func(string) { g.SetReadOnly(true) }
	g.Replace(0, 0, "x")
	if !g.ed.readOnly {
		t.Errorf("SetReadOnly(true) from OnChange during Replace lost")
	}
	// A nested Replace from OnChange of a read-only field is still a
	// program's edit and applies.
	h := NewTextField("")
	h.SetReadOnly(true)
	done := false
	h.OnChange = func(string) {
		if !done {
			done = true
			h.Replace(len(h.Text()), len(h.Text()), "y")
		}
	}
	h.Replace(0, 0, "x")
	if h.Text() != "xy" {
		t.Errorf("nested Replace on a read-only field: text %q, want %q", h.Text(), "xy")
	}
}
