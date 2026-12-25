// Package ast defines the syntax tree produced by the script/js/parser
// package for ECMAScript source text.
//
// String values (identifier names, string literal values, template
// strings) are stored as Go strings in WTF-8: UTF-8 extended so that lone
// UTF-16 surrogates, which ECMAScript strings may contain, are encoded as
// three-byte sequences. Use the wtf8 helpers in this package to convert to
// and from UTF-16.
//
// # Status
//
// Experimental: this is the tree only. The parser and the engine that
// use it are not built yet, so nothing here has been checked against a
// reference, and the types may change when they are. Until then the
// package is a sketch under internal/sketch, not public API; it moves to
// script/js/ast when a parser builds these trees (API.md, "Stability and
// experimental packages").
package ast

// Pos is a byte offset into the source text (Program.Source), so a
// source is at most math.MaxInt32 bytes.
type Pos int32

// Node is implemented by every syntax tree node.
type Node interface {
	Start() Pos
	End() Pos
}

// Expr is an expression node.
type Expr interface {
	Node
	exprNode()
}

// Stmt is a statement or declaration node.
type Stmt interface {
	Node
	stmtNode()
}

// Pattern is a binding or assignment target: *Ident, *ArrayPattern,
// *ObjectPattern, *AssignPattern (target with default) and, for
// assignment targets only, *Member, *CallExpr (sloppy web compatibility)
// and *ParenExpr around a simple target. The parentheses are kept because
// (f) = function () {} does not name the function (IsIdentifierRef is
// false for a parenthesised target) while f = function () {} does.
type Pattern interface {
	Node
	patternNode()
}

// Span holds the source range of a node.
type Span struct{ From, To Pos }

// Start returns the offset of the first byte of the node.
func (s Span) Start() Pos { return s.From }

// End returns the offset just past the last byte of the node.
func (s Span) End() Pos { return s.To }

// ---------------------------------------------------------------------------
// Programs

// Program is a parsed Script or Module.
type Program struct {
	Span
	Module bool
	Strict bool // script begins with "use strict" (always true for modules)
	Body   []Stmt
	Scope  *Scope // filled in by the parser
	// Source is the source text in WTF-8: eval and new Function take
	// strings that may hold lone surrogates.
	Source string
}

// ---------------------------------------------------------------------------
// Expressions

// Ident is an identifier reference or binding.
type Ident struct {
	Span
	Name string
	// Ref is set by scope analysis for references and bindings.
	Ref *Binding
}

// PrivateName is #name (used in member access and `#x in obj`).
type PrivateName struct {
	Span
	Name string // without the '#'
}

// NullLit is the null literal.
type NullLit struct{ Span }

// BoolLit is a boolean literal.
type BoolLit struct {
	Span
	Value bool
}

// NumLit is a numeric literal.
type NumLit struct {
	Span
	Value float64
	Raw   string
}

// BigIntLit holds the decimal digits of a BigInt literal (without 'n').
type BigIntLit struct {
	Span
	Digits string // normalised to base 10
}

// StrLit is a string literal.
type StrLit struct {
	Span
	Value string // WTF-8
	// HasOctal reports a legacy octal escape or \8 \9 (an early error in
	// strict code and templates).
	HasOctal bool
}

// RegExpLit is a regular expression literal.
type RegExpLit struct {
	Span
	Pattern string // as written in the source, between the slashes
	Flags   string
}

// TemplateLit is `a${b}c`. Cooked[i] is nil-like (Invalid[i]=true) when the
// segment contains an invalid escape (only allowed in tagged templates).
type TemplateLit struct {
	Span
	Raw     []string
	Cooked  []string
	Invalid []bool
	Exprs   []Expr
}

// TaggedTemplate is a tagged template expression.
type TaggedTemplate struct {
	Span
	Tag   Expr
	Quasi *TemplateLit
}

// ThisExpr is a this expression.
type ThisExpr struct{ Span }

// SuperExpr appears only as the callee of a call or the object of a member.
type SuperExpr struct{ Span }

// ArrayLit is an array literal.
type ArrayLit struct {
	Span
	Elems []Expr // nil entries are holes; *Spread for ...x
}

// Spread is a spread element in an array literal or call.
type Spread struct {
	Span
	Arg Expr
}

// PropKind classifies object literal and class members.
type PropKind uint8

const (
	// PropInit is a key: value property. It is the zero value.
	PropInit PropKind = iota
	// PropGet is a getter.
	PropGet
	// PropSet is a setter.
	PropSet
	// PropMethod is a method.
	PropMethod
	PropSpread    // ...expr in object literal (Value holds the expression)
	PropShorthand // {a} - Key and Value are the same *Ident, so a walk visits it twice
)

// Property is a member of an object literal.
type Property struct {
	Span
	Kind     PropKind
	Key      Expr // *Ident (name), *StrLit, *NumLit, *BigIntLit, *PrivateName (class), or computed expr
	Computed bool
	Value    Expr
	// Init is set for shorthand with initializer {a = 1}, which is only
	// valid when the literal becomes a destructuring pattern.
	Init Expr
}

// ObjectLit is an object literal.
type ObjectLit struct {
	Span
	Props []*Property
}

// Func is a function, method, arrow, getter/setter or class constructor.
type Func struct {
	Span
	Name   *Ident // nil for anonymous
	Params []Pattern
	// Rest is the rest parameter (...x, ...[a, b]), or nil. It is not in
	// Params. SimpleParam is false when Rest != nil. The length property
	// is the number of Params before the first *AssignPattern.
	Rest        Pattern
	Body        []Stmt // for expression-bodied arrows: one *ReturnStmt
	ExprBody    bool
	Arrow       bool
	Async       bool
	Generator   bool
	Method      bool // concise method, getter, setter (has HomeObject)
	Kind        FuncKind
	Strict      bool
	SimpleParam bool
	// Source text range for Function.prototype.toString.
	SrcFrom, SrcTo Pos
	Scope          *Scope // function scope (parameters and var)
	BodyScope      *Scope // separate lexical scope when parameters have expressions
	// UsesArgs, UsesThis, HasDirectEval are filled in by scope analysis.
	UsesArgs      bool
	UsesThis      bool
	HasDirectEval bool
	// ArgumentsBinding is the implicit `arguments` binding, if needed.
	ArgumentsBinding *Binding
	// FuncNameBinding is the binding of a named function expression's
	// own name in its intermediate scope.
	FuncNameBinding *Binding
	FuncNameScope   *Scope
	// Class constructor data
	ClassFields bool // constructor must run field initialisers
	Derived     bool // constructor of a class with extends
}

// FuncKind distinguishes special function forms.
type FuncKind uint8

const (
	// FuncNormal is an ordinary function. It is the zero value.
	FuncNormal FuncKind = iota
	// FuncGetter is a getter.
	FuncGetter
	// FuncSetter is a setter.
	FuncSetter
	// FuncClassConstructor is a class constructor.
	FuncClassConstructor
	FuncClassField // synthetic initialiser for a field or static block
)

// FuncExpr is a function expression.
type FuncExpr struct {
	Span
	F *Func
}

// ArrowFunc is an arrow function expression.
type ArrowFunc struct {
	Span
	F *Func
}

// ClassExpr is a class expression.
type ClassExpr struct {
	Span
	C *Class
}

// Class is the shared body of class declarations and expressions.
type Class struct {
	Span
	Name    *Ident
	Super   Expr
	Ctor    *Func // nil when the class has no explicit constructor
	Members []*ClassMember
	Scope   *Scope // class scope (binding of the class name, private names)
	// SrcFrom/SrcTo for toString.
	SrcFrom, SrcTo Pos
	// NameBinding is the inner binding of the class name.
	NameBinding *Binding
	// Private names declared in the class body.
	PrivateNames map[string]PrivateKind
}

// PrivateKind records how a private name is declared.
type PrivateKind uint8

const (
	// PrivField is a private field.
	PrivField PrivateKind = iota + 1
	// PrivMethod is a private method.
	PrivMethod
	// PrivGetter is a private getter.
	PrivGetter
	// PrivSetter is a private setter.
	PrivSetter
	PrivAccessor // getter and setter
)

// MemberKind classifies class members.
type MemberKind uint8

const (
	// MemberMethod is a method. It is the zero value.
	MemberMethod MemberKind = iota
	// MemberGetter is a getter.
	MemberGetter
	// MemberSetter is a setter.
	MemberSetter
	// MemberField is a field.
	MemberField
	// MemberStaticBlock is a static initialisation block.
	MemberStaticBlock
	MemberAccessor // `accessor x` auto-accessor (decorators proposal)
)

// ClassMember is one member of a class body.
type ClassMember struct {
	Span
	Kind     MemberKind
	Static   bool
	Key      Expr // *Ident, *StrLit, *NumLit, *BigIntLit, *PrivateName or computed
	Computed bool
	Value    *Func // method body, or field initialiser / static block as FuncClassField
}

// UnaryExpr is a unary expression.
type UnaryExpr struct {
	Span
	Op  Token // Sub, Add, Not, BitNot, Typeof, Void, Delete
	Arg Expr
}

// UpdateExpr is a prefix or postfix ++ or -- expression.
type UpdateExpr struct {
	Span
	Op     Token // Inc or Dec
	Prefix bool
	Arg    Expr
}

// BinaryExpr is a binary operator expression; &&, || and ?? are LogicalExpr.
type BinaryExpr struct {
	Span
	Op    Token
	Left  Expr // may be *PrivateName for `#x in o`
	Right Expr
}

// LogicalExpr is &&, || or ??.
type LogicalExpr struct {
	Span
	Op    Token
	Left  Expr
	Right Expr
}

// AssignExpr is an assignment expression.
type AssignExpr struct {
	Span
	Op     Token // Assign or compound (AddAssign, ..., AndAssign, OrAssign, NullishAssign)
	Target Pattern
	Value  Expr
}

// CondExpr is a conditional (ternary) expression.
type CondExpr struct {
	Span
	Test, Cons, Alt Expr
}

// CallExpr is a call expression.
type CallExpr struct {
	Span
	Callee   Expr
	Args     []Expr
	Optional bool // callee?.()
	// InChain is true when this node is part of an optional chain.
	InChain bool
}

// NewExpr is a new expression.
type NewExpr struct {
	Span
	Callee Expr
	Args   []Expr
}

// Member is obj.prop, obj[prop] or obj.#priv.
type Member struct {
	Span
	Object   Expr
	Prop     Expr // *Ident when !Computed, *PrivateName for private access
	Computed bool
	Optional bool // obj?.prop
	InChain  bool
}

// OptionalChain wraps the outermost node of an optional chain a?.b.c so
// that short-circuiting knows where to jump.
type OptionalChain struct {
	Span
	X Expr
}

// SeqExpr is a comma (sequence) expression.
type SeqExpr struct {
	Span
	List []Expr
}

// YieldExpr is a yield or yield* expression.
type YieldExpr struct {
	Span
	Arg      Expr // may be nil
	Delegate bool
}

// AwaitExpr is an await expression.
type AwaitExpr struct {
	Span
	Arg Expr
}

// MetaProp is new.target or import.meta.
type MetaProp struct {
	Span
	Meta, Prop string
}

// ImportCall is import(specifier[, options]).
type ImportCall struct {
	Span
	Spec    Expr
	Options Expr
	Phase   string // "", "source" or "defer"
}

// ParenExpr records parenthesised expressions (needed for early errors and
// function name inference); the compiler treats it transparently. As a
// Pattern it is a parenthesised simple assignment target such as the (a)
// in (a) = 1 or [(o.p)] = xs: X is then an *Ident, *Member, *CallExpr or
// another *ParenExpr, never a binding or a destructuring pattern.
type ParenExpr struct {
	Span
	X Expr
}

// ---------------------------------------------------------------------------
// Patterns

// ArrayPattern is an array destructuring pattern.
type ArrayPattern struct {
	Span
	Elems []Pattern // nil entries are holes
	Rest  Pattern
}

// PatternProp is one property of an object pattern.
type PatternProp struct {
	Span
	Key      Expr // *Ident, *StrLit, *NumLit, *BigIntLit, or computed expr
	Computed bool
	Value    Pattern
}

// ObjectPattern is an object destructuring pattern.
type ObjectPattern struct {
	Span
	Props []*PatternProp
	Rest  Pattern
}

// AssignPattern is a pattern with a default value.
type AssignPattern struct {
	Span
	Target  Pattern
	Default Expr
}

func (*Ident) patternNode()         {}
func (*Member) patternNode()        {}
func (*ArrayPattern) patternNode()  {}
func (*ObjectPattern) patternNode() {}
func (*AssignPattern) patternNode() {}

// Call expressions are only valid targets in sloppy non-strict code for
// web compatibility (f() = 1 throws a ReferenceError at runtime).
func (*CallExpr) patternNode() {}

func (*ParenExpr) patternNode() {}

func (*Ident) exprNode()          {}
func (*PrivateName) exprNode()    {}
func (*NullLit) exprNode()        {}
func (*BoolLit) exprNode()        {}
func (*NumLit) exprNode()         {}
func (*BigIntLit) exprNode()      {}
func (*StrLit) exprNode()         {}
func (*RegExpLit) exprNode()      {}
func (*TemplateLit) exprNode()    {}
func (*TaggedTemplate) exprNode() {}
func (*ThisExpr) exprNode()       {}
func (*SuperExpr) exprNode()      {}
func (*ArrayLit) exprNode()       {}
func (*Spread) exprNode()         {}
func (*ObjectLit) exprNode()      {}
func (*FuncExpr) exprNode()       {}
func (*ArrowFunc) exprNode()      {}
func (*ClassExpr) exprNode()      {}
func (*UnaryExpr) exprNode()      {}
func (*UpdateExpr) exprNode()     {}
func (*BinaryExpr) exprNode()     {}
func (*LogicalExpr) exprNode()    {}
func (*AssignExpr) exprNode()     {}
func (*CondExpr) exprNode()       {}
func (*CallExpr) exprNode()       {}
func (*NewExpr) exprNode()        {}
func (*Member) exprNode()         {}
func (*OptionalChain) exprNode()  {}
func (*SeqExpr) exprNode()        {}
func (*YieldExpr) exprNode()      {}
func (*AwaitExpr) exprNode()      {}
func (*MetaProp) exprNode()       {}
func (*ImportCall) exprNode()     {}
func (*ParenExpr) exprNode()      {}
func (*ArrayPattern) exprNode()   {}
func (*ObjectPattern) exprNode()  {}
func (*AssignPattern) exprNode()  {}

// ---------------------------------------------------------------------------
// Statements

// ExprStmt is an expression statement.
type ExprStmt struct {
	Span
	X Expr
	// Directive is the raw directive text if this statement is part of a
	// directive prologue.
	Directive string
}

// VarKind is the keyword of a [VarDecl].
type VarKind uint8

const (
	// Var is a var declaration. It is the zero value.
	Var VarKind = iota
	// Let is a let declaration.
	Let
	// Const is a const declaration.
	Const
	// Using is a using declaration (explicit resource management).
	Using
	// AwaitUsing is an "await using" declaration.
	AwaitUsing
)

// VarDecl is a var, let, const or using declaration.
type VarDecl struct {
	Span
	Kind  VarKind
	Decls []*Declarator
}

// Declarator is one declarator of a variable declaration: a target with an optional initialiser.
type Declarator struct {
	Span
	Target Pattern
	Init   Expr
}

// FuncDecl is a function declaration.
type FuncDecl struct {
	Span
	F *Func
	// AnnexB is set when a sloppy-mode block-level function also creates a
	// var binding in the enclosing function (B.3.3).
	AnnexB *Binding
}

// ClassDecl is a class declaration.
type ClassDecl struct {
	Span
	C *Class
}

// BlockStmt is a block statement.
type BlockStmt struct {
	Span
	Body  []Stmt
	Scope *Scope // nil when the block declares nothing
}

// EmptyStmt is an empty statement.
type EmptyStmt struct{ Span }

// DebuggerStmt is a debugger statement.
type DebuggerStmt struct{ Span }

// IfStmt is an if statement. For the Annex B form if (x) function f() {}
// (sloppy only, B.3.4), the parser wraps the function declaration in a
// synthetic *BlockStmt with the declaration's span, so Cons and Alt are
// never a bare *FuncDecl.
type IfStmt struct {
	Span
	Test Expr
	Cons Stmt
	Alt  Stmt
}

// ForStmt is a three-part for statement; for-in and for-of are ForInStmt.
type ForStmt struct {
	Span
	Init   Node // *VarDecl, Expr or nil
	Test   Expr
	Update Expr
	Body   Stmt
	Scope  *Scope // lexical declarations in Init
}

// ForInStmt covers for-in, for-of and for-await-of.
type ForInStmt struct {
	Span
	Of    bool
	Await bool
	Left  Node // *VarDecl (single declarator) or Pattern
	Right Expr
	Body  Stmt
	Scope *Scope
}

// WhileStmt is a while statement.
type WhileStmt struct {
	Span
	Test Expr
	Body Stmt
}

// DoWhileStmt is a do-while statement.
type DoWhileStmt struct {
	Span
	Body Stmt
	Test Expr
}

// ContinueStmt is a continue statement.
type ContinueStmt struct {
	Span
	Label string
}

// BreakStmt is a break statement.
type BreakStmt struct {
	Span
	Label string
}

// ReturnStmt is a return statement.
type ReturnStmt struct {
	Span
	Arg Expr
}

// WithStmt is a with statement.
type WithStmt struct {
	Span
	Object Expr
	Body   Stmt
	// Scope is the ScopeWith object environment the body runs in; it is
	// Dynamic, so references that pass through it are looked up by name.
	Scope *Scope
}

// SwitchStmt is a switch statement.
type SwitchStmt struct {
	Span
	Disc  Expr
	Cases []*SwitchCase
	Scope *Scope
}

// SwitchCase is one case or default clause of a switch statement.
type SwitchCase struct {
	Span
	Test Expr // nil for default
	Body []Stmt
}

// LabeledStmt is a labelled statement.
type LabeledStmt struct {
	Span
	Label string
	Body  Stmt
}

// ThrowStmt is a throw statement.
type ThrowStmt struct {
	Span
	Arg Expr
}

// TryStmt is a try statement.
type TryStmt struct {
	Span
	Block      *BlockStmt
	Param      Pattern // nil for catch without binding
	Handler    *BlockStmt
	Finally    *BlockStmt
	CatchScope *Scope
}

// Module items

// ImportSpec is one import specifier.
type ImportSpec struct {
	Span
	// Imported is the export name (WTF-8), "default" for a default import,
	// or "*" for a namespace import. A module may export a name that is
	// literally "*" (export { x as "*" }), so test Namespace, not Imported,
	// to tell import * as ns from import { "*" as ns }.
	Imported  string
	Local     *Ident
	Namespace bool // import * as Local
}

// ImportDecl is an import declaration.
type ImportDecl struct {
	Span
	Specs []*ImportSpec
	From  string
	Attrs map[string]string
	Phase string // "", "source", "defer"
}

// ExportSpec is one export specifier.
type ExportSpec struct {
	Span
	// Local is the local name or, in re-exports, the imported export name.
	// It is always a name, even when that name is "*" (export { "*" as x }
	// from "m"); a namespace re-export is ExportDecl.Star instead.
	Local    string
	Exported string
	LocalRef *Ident // for local exports
}

// ExportDecl covers export var/let/const/function/class, export default,
// export { a as b } [from "m"], export * [as ns] from "m".
type ExportDecl struct {
	Span
	Decl    Stmt // declaration form
	Default Node // export default expression (Expr) or *FuncDecl/*ClassDecl
	Specs   []*ExportSpec
	From    string
	HasFrom bool
	Star    bool // export * from / export * as ns from
	// StarName is the ns of export * as ns from "m". The name may be ""
	// (export * as "" from "m"), so HasStarName tells that form from
	// export * from "m".
	StarName    string
	HasStarName bool
	Attrs       map[string]string
	// DefaultBinding is the synthetic *default* binding for anonymous
	// default exports.
	DefaultBinding *Binding
}

func (*ExprStmt) stmtNode()     {}
func (*VarDecl) stmtNode()      {}
func (*FuncDecl) stmtNode()     {}
func (*ClassDecl) stmtNode()    {}
func (*BlockStmt) stmtNode()    {}
func (*EmptyStmt) stmtNode()    {}
func (*DebuggerStmt) stmtNode() {}
func (*IfStmt) stmtNode()       {}
func (*ForStmt) stmtNode()      {}
func (*ForInStmt) stmtNode()    {}
func (*WhileStmt) stmtNode()    {}
func (*DoWhileStmt) stmtNode()  {}
func (*ContinueStmt) stmtNode() {}
func (*BreakStmt) stmtNode()    {}
func (*ReturnStmt) stmtNode()   {}
func (*WithStmt) stmtNode()     {}
func (*SwitchStmt) stmtNode()   {}
func (*LabeledStmt) stmtNode()  {}
func (*ThrowStmt) stmtNode()    {}
func (*TryStmt) stmtNode()      {}
func (*ImportDecl) stmtNode()   {}
func (*ExportDecl) stmtNode()   {}
