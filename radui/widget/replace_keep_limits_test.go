package widget

import "testing"

// #334 (2.1 part): Replace (replaceKeep) must not change MaxLength or
// ReadOnly while it runs OnChange and bound Value subscribers. The 2.0.x
// part is in replace_keep_fields_test.go, kept the same as on main.

func TestReplaceKeepMaxLenDuringOnChange(t *testing.T) {
	f := NewTextField("")
	f.SetMaxLength(10)
	f.SetText("abc")
	seen := -1
	f.OnChange = func(s string) { seen = f.MaxLength() }
	f.Replace(3, 3, "d")
	if seen != 10 {
		t.Errorf("MaxLength() inside OnChange during Replace = %d, want 10", seen)
	}
	a := NewTextArea()
	a.SetMaxLength(5)
	a.SetText("ab")
	done := false
	a.OnChange = func(s string) {
		if !done {
			done = true
			a.Replace(len(a.Text()), len(a.Text()), "0123456789")
		}
	}
	a.Replace(0, 0, "x")
	if len([]rune(a.Text())) > 5 {
		t.Errorf("nested Replace from OnChange passed MaxLength 5: %q", a.Text())
	}
	g := NewTextField("")
	g.OnChange = func(string) { g.SetMaxLength(3) }
	g.SetMaxLength(10)
	g.Replace(0, 0, "a")
	if g.MaxLength() != 3 {
		t.Errorf("SetMaxLength(3) from OnChange during Replace lost: MaxLength=%d", g.MaxLength())
	}
}

func TestReplaceKeepMaxLenBoundSubscriber(t *testing.T) {
	a := NewTextArea()
	a.SetMaxLength(5)
	v := NewValue("ab")
	a.BindText(v)
	v.Subscribe(func(s string) {
		if s == "xab" {
			a.Replace(len(s), len(s), "0123456789")
		}
	})
	a.Replace(0, 0, "x")
	if n := len([]rune(a.Text())); n > 5 {
		t.Errorf("Replace from a bound Value's subscriber passed MaxLength 5: %q (v=%q)", a.Text(), v.Get())
	}
}

func TestReplaceKeepReadOnlyGetterDuringOnChange(t *testing.T) {
	f := NewTextField("")
	f.SetReadOnly(true)
	seen := true
	f.OnChange = func(string) { seen = f.ReadOnly() }
	f.Replace(0, 0, "x")
	if !seen {
		t.Errorf("ReadOnly() inside OnChange during Replace on a read-only field = false")
	}
	if f.Text() != "x" {
		t.Errorf("Replace on a read-only field: text %q, want %q", f.Text(), "x")
	}
	g := NewTextArea()
	g.OnChange = func(string) { g.SetReadOnly(true) }
	g.Replace(0, 0, "x")
	if !g.ReadOnly() {
		t.Errorf("SetReadOnly(true) from OnChange during Replace lost")
	}
}
