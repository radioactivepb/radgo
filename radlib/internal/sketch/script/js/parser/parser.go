// Package parser parses ECMAScript 2026 source text into the syntax tree
// of script/js/ast: a lexer, a recursive-descent parser with cover
// grammars, all early errors, regular expression literals validated with
// text/regex, and a resolver that fills ast.Scope, Ident.Ref, Captured,
// Dynamic, UsesArgs, UsesThis and the Annex B function bindings.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// # Status
//
// Experimental: API sketch only: bodies panic with "unimplemented". See
// script/js/DESIGN.md.
//
// # When to use it
//
// Use parser for tools that read JavaScript without running it: linters,
// minifiers, syntax checks, source maps, dependency scanners. To run code,
// use script/js, which parses internally (CompileScript, Realm.Eval). The
// tree is ECMAScript 2026 only: no TypeScript, JSX or stage 3 syntax
// (decorators, import defer, source phase imports).
//
// # Quick start
//
//	prog, err := parser.ParseScript(src, parser.Options{Name: "app.js"})
//	var se *parser.SyntaxError
//	if errors.As(err, &se) {
//		fmt.Printf("%s:%d:%d: %s\n", se.Name, se.Line, se.Column, se.Msg)
//		return
//	}
//	if err != nil { // *parser.LimitError: too large or too deeply nested
//		return
//	}
//	for _, st := range prog.Body { // ast.Stmt nodes; see script/js/ast
//		fmt.Printf("%T at byte %d\n", st, st.Start())
//	}
//
// Positions in the tree are byte offsets into src (ast.Pos); SyntaxError
// also gives a 1-based line and a column in UTF-16 code units.
//
// # Hostile input
//
// Parsing is linear in the source length. Recursion is bounded by
// Options.MaxDepth on every recursive production; left-associative chains
// (a+b+c, a.b.c, f()(), a,b) are loops and are not limited, because
// minified code has long ones, so every pass over the tree (ast.Walk, the
// resolver, the compiler) walks left spines with an explicit stack. Arrow
// heads are parsed once and converted, never re-parsed.
package parser

import "git.radon.win/radon/radgo/radlib/internal/sketch/script/js/ast"

// Goal is the grammar goal symbol.
type Goal uint8

// Goals. The zero value is Script.
const (
	GoalScript Goal = iota
	GoalModule
	// GoalEval is the body of an eval call; see Options.Eval.
	GoalEval
)

// Defaults for Options.
const (
	DefaultMaxDepth       = 1000
	DefaultMaxSourceBytes = 64 << 20
	// MaxSourceBytes is the largest source any Options allows (ast.Pos is
	// an int32).
	MaxSourceBytes = 1<<31 - 1
)

// Options configure a parse. The zero value parses a sloppy script with
// the default limits.
type Options struct {
	Goal Goal
	// Strict parses in strict mode from the start (strict direct eval,
	// test262 onlyStrict). Modules are always strict.
	Strict bool
	// Eval describes the context of a direct eval; nil for indirect eval
	// and other goals.
	Eval *EvalContext
	// MaxDepth bounds recursion: nesting of every recursive production
	// except left-associative chains. 0 means DefaultMaxDepth.
	MaxDepth int
	// MaxSourceBytes bounds len(src). 0 means DefaultMaxSourceBytes;
	// values above MaxSourceBytes are clamped to it. The tree costs up to
	// about 40 bytes per source byte, so hosts should size this.
	MaxSourceBytes int
	// Name is used in error messages.
	Name string
}

// EvalContext is what a direct eval inherits from its caller for early
// errors (PerformEval steps 7-12). The zero value is the context of
// top-level code: new.target, super and super() are all errors.
type EvalContext struct {
	InFunction              bool // new.target allowed
	InMethod                bool // super.x allowed
	InDerivedConstructor    bool // super() allowed
	InClassFieldInitializer bool // arguments forbidden
	// PrivateNames are the private names visible at the call site
	// (the running PrivateEnvironment chain), without '#'.
	PrivateNames []string
}

// Parse parses src (WTF-8) for opts.Goal. On success the tree is fully
// resolved. The error is a *SyntaxError or a *LimitError; only the first
// error is reported. Parse is safe for concurrent use; the returned
// tree is owned by the caller and refers to no shared state.
func Parse(src string, opts Options) (*ast.Program, error) { panic("unimplemented") }

// ParseScript is Parse with GoalScript.
func ParseScript(src string, opts Options) (*ast.Program, error) {
	opts.Goal = GoalScript
	return Parse(src, opts)
}

// ParseModule is Parse with GoalModule.
func ParseModule(src string, opts Options) (*ast.Program, error) {
	opts.Goal = GoalModule
	return Parse(src, opts)
}

// FunctionKind selects the dynamic function constructor for ParseFunction.
type FunctionKind uint8

// Dynamic function kinds (CreateDynamicFunction).
const (
	FunctionNormal FunctionKind = iota
	FunctionGenerator
	FunctionAsync
	FunctionAsyncGenerator
)

// ParseFunction parses the parameters and body given to Function and its
// relatives separately, as CreateDynamicFunction requires (so
// "a){", "}" cannot escape), and returns a program whose body is the one
// function expression.
func ParseFunction(kind FunctionKind, params, body string, opts Options) (*ast.Program, error) {
	panic("unimplemented")
}

// SyntaxError is a syntax or early error. It is plain data, safe to keep
// and to use from any goroutine.
type SyntaxError struct {
	Pos    ast.Pos // byte offset
	Line   int     // 1-based
	Column int     // 1-based, in UTF-16 code units, as browsers report
	Msg    string
	Name   string // Options.Name
}

// Error formats "name:line:column: SyntaxError: msg".
func (e *SyntaxError) Error() string { panic("unimplemented") }

// LimitError reports that the source passed MaxSourceBytes or MaxDepth.
// Plain data, like SyntaxError.
// It is not a SyntaxError: the engine turns it into a RangeError, as V8
// does for over-deep code.
type LimitError struct {
	Pos   ast.Pos
	Limit string // "MaxDepth" or "MaxSourceBytes"
	Name  string
}

// Error formats "name: source exceeds Limit".
func (e *LimitError) Error() string { panic("unimplemented") }
