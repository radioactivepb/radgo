package ast

// ScopeKind classifies a scope created during scope analysis.
type ScopeKind uint8

const (
	ScopeScript ScopeKind = iota
	ScopeModule
	ScopeEval
	ScopeFunction
	ScopeBlock
	ScopeCatch
	ScopeClass
	ScopeFuncName // holds a named function expression's own name
	ScopeWith
)

// Scope is a lexical scope. The parser's resolver fills these in; the
// compiler uses them to place bindings in registers or heap environments.
type Scope struct {
	Kind     ScopeKind
	Parent   *Scope
	Func     *Func // enclosing function, nil at top level
	Strict   bool
	Bindings []*Binding // in declaration order
	Children []*Scope

	// Dynamic is true when names in this scope can change at run time:
	// a sloppy direct eval may add var bindings, or the scope is a with.
	Dynamic bool

	byName map[string]*Binding
}

// Lookup returns the binding declared directly in s, or nil. A nil s has
// no bindings.
func (s *Scope) Lookup(name string) *Binding {
	if s == nil {
		return nil
	}
	return s.byName[name]
}

// Declare adds b to s. It does not check for redeclaration: declaring a
// name twice appends both bindings to Bindings, and Lookup then returns
// the later one.
func (s *Scope) Declare(b *Binding) {
	if s.byName == nil {
		s.byName = make(map[string]*Binding)
	}
	b.Scope = s
	s.byName[b.Name] = b
	s.Bindings = append(s.Bindings, b)
}

// BindingKind says how a name was declared.
type BindingKind uint8

const (
	BindVar BindingKind = iota
	BindLet
	BindConst
	BindClass
	BindFunc  // function declaration
	BindParam // formal parameter
	BindCatch // catch parameter
	BindImport
	BindFuncName  // named function expression's own name
	BindArguments // implicit arguments object
	BindUsing
)

// Binding is one declared name.
type Binding struct {
	Name  string
	Kind  BindingKind
	Scope *Scope
	// Captured is set when the binding is referenced from a nested
	// function (or is visible to direct eval) and must live in a heap
	// environment rather than a register.
	Captured bool
	// NeedsTDZ is set when a reference may run before initialisation.
	NeedsTDZ bool
	// Index is assigned by the compiler.
	Index int
}
