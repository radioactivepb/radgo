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

// isIdentifierRef is the spec's IsIdentifierRef on an assignment target,
// as the compiler will need it for NamedEvaluation.
func isIdentifierRef(p Pattern) bool {
	_, ok := p.(*Ident)
	return ok
}

// TestParenthesisedTarget checks that fn = function () {} and
// (fn) = function () {} stay distinguishable. test262
// language/expressions/assignment/fn-name-lhs-cover.js requires the
// second to leave the function's name empty.
func TestParenthesisedTarget(t *testing.T) {
	fn := func() Expr { return &FuncExpr{F: &Func{}} }
	plain := &AssignExpr{Op: Assign, Target: &Ident{Name: "fn"}, Value: fn()}
	cover := &AssignExpr{Op: Assign, Target: &ParenExpr{X: &Ident{Name: "fn"}}, Value: fn()}
	if !isIdentifierRef(plain.Target) || isIdentifierRef(cover.Target) {
		t.Fatal("parenthesised target not distinguishable from a plain identifier")
	}
	// The same rule applies to destructuring defaults: [(fn) = function () {}] = [].
	elem := &AssignPattern{Target: &ParenExpr{X: &Ident{Name: "fn"}}, Default: fn()}
	if isIdentifierRef(elem.Target) {
		t.Fatal("parenthesised destructuring target lost its parentheses")
	}
}
