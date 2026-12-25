package ast_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/internal/sketch/script/js/ast"
)

// Example builds the tree the parser would produce for a short script by
// hand, then walks it. Spans are byte offsets into Program.Source.
func Example() {
	src := "let x = a + 1;"
	sum := &ast.BinaryExpr{
		Span:  ast.Span{From: 8, To: 13},
		Op:    ast.Add,
		Left:  &ast.Ident{Span: ast.Span{From: 8, To: 9}, Name: "a"},
		Right: &ast.NumLit{Span: ast.Span{From: 12, To: 13}, Value: 1, Raw: "1"},
	}
	decl := &ast.VarDecl{
		Span: ast.Span{From: 0, To: 14},
		Kind: ast.Let,
		Decls: []*ast.Declarator{{
			Span:   ast.Span{From: 4, To: 13},
			Target: &ast.Ident{Span: ast.Span{From: 4, To: 5}, Name: "x"},
			Init:   sum,
		}},
	}
	prog := &ast.Program{Span: ast.Span{From: 0, To: 14}, Source: src, Body: []ast.Stmt{decl}}

	for _, s := range prog.Body {
		d := s.(*ast.VarDecl)
		for _, dc := range d.Decls {
			name := dc.Target.(*ast.Ident).Name
			init := prog.Source[dc.Init.Start():dc.Init.End()]
			fmt.Printf("%s = %q\n", name, init)
			if b, ok := dc.Init.(*ast.BinaryExpr); ok {
				fmt.Println("operator:", b.Op)
			}
		}
	}
	// Output:
	// x = "a + 1"
	// operator: +
}

// ExampleScope declares bindings in nested scopes and resolves a name by
// walking out through Parent, as a resolver does. Lookup looks only at
// the scope it is called on.
func ExampleScope() {
	top := &ast.Scope{Kind: ast.ScopeScript}
	top.Declare(&ast.Binding{Name: "x", Kind: ast.BindVar})
	fn := &ast.Scope{Kind: ast.ScopeFunction, Parent: top}
	fn.Declare(&ast.Binding{Name: "y", Kind: ast.BindParam})
	top.Children = append(top.Children, fn)

	resolve := func(s *ast.Scope, name string) *ast.Binding {
		for ; s != nil; s = s.Parent {
			if b := s.Lookup(name); b != nil {
				return b
			}
		}
		return nil
	}
	for _, name := range []string{"y", "x", "z"} {
		b := resolve(fn, name)
		switch {
		case b == nil:
			fmt.Println(name, "is unresolved (a global)")
		case b.Scope == fn:
			fmt.Println(name, "is local")
		default:
			// A use from an inner function means the binding is captured.
			b.Captured = true
			fmt.Println(name, "is captured from an outer scope")
		}
	}
	fmt.Println(fn.Lookup("x") == nil)
	// Output:
	// y is local
	// x is captured from an outer scope
	// z is unresolved (a global)
	// true
}

// ExampleEncodeWTF8 shows how strings holding lone UTF-16 surrogates,
// which ECMAScript allows, are kept in Go strings.
func ExampleEncodeWTF8() {
	// "a", the pair for U+1F600, and a lone high surrogate.
	s := ast.EncodeWTF8([]uint16{'a', 0xD83D, 0xDE00, 0xD800})
	fmt.Printf("% x\n", s)
	fmt.Printf("%#04x\n", ast.DecodeWTF8(s))
	// Output:
	// 61 f0 9f 98 80 ed a0 80
	// [0x0061 0xd83d 0xde00 0xd800]
}

// ExampleToken_BinaryOf rewrites a compound assignment such as x += 2
// into its operator, as a compiler lowering x = x + 2 does.
func ExampleToken_BinaryOf() {
	for _, op := range []ast.Token{ast.AddAssign, ast.NullishAssign, ast.Assign} {
		fmt.Println(op, op.IsAssign(), op.BinaryOf())
	}
	// Output:
	// += true +
	// ??= true ??
	// = true illegal
}
