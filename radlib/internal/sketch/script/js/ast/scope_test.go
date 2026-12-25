package ast

import "testing"

// TestLookupNilScope checks that Lookup on a nil *Scope reports no
// binding. Func.BodyScope and BlockStmt.Scope are nil when there is
// nothing to declare, and a resolver walking them should not panic.
func TestLookupNilScope(t *testing.T) {
	var f Func
	if b := f.BodyScope.Lookup("x"); b != nil {
		t.Fatalf("nil scope returned %v", b)
	}
	s := &Scope{}
	s.Declare(&Binding{Name: "x"})
	if s.Lookup("x") == nil || s.Lookup("y") != nil {
		t.Fatal("Lookup on a real scope is wrong")
	}
}
