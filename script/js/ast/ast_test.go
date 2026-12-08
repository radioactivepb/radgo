package ast

import "testing"

// TestRestParameter checks that function (a, ...b) {} and the arrow
// (...[x, y]) => 0 can be represented: before Func.Rest there was no
// Pattern for a rest element in a parameter list.
func TestRestParameter(t *testing.T) {
	f := &Func{
		Params: []Pattern{&Ident{Name: "a"}},
		Rest:   &Ident{Name: "b"},
	}
	if len(f.Params) != 1 || f.Rest.(*Ident).Name != "b" {
		t.Fatalf("rest parameter not kept: %+v", f)
	}
	arrow := &Func{Arrow: true, Rest: &ArrayPattern{Elems: []Pattern{&Ident{Name: "x"}, &Ident{Name: "y"}}}}
	if _, ok := arrow.Rest.(*ArrayPattern); !ok {
		t.Fatalf("rest parameter pattern not kept: %T", arrow.Rest)
	}
}
