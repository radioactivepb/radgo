package shade

import (
	"fmt"
	"math"
	"strings"
)

// scalar is what a single number is.
type scalar uint8

const (
	kVoid scalar = iota
	kBool
	kInt
	kUint
	kFloat
	kSampler
)

// Type is a type. Those without Elem and Struct are compared by pointer: see
// vector and matrix.
type Type struct {
	Kind   scalar // of the numbers in it, for scalars, vectors and matrices
	Rows   int    // of a vector or matrix; 1 for a scalar
	Cols   int    // of a matrix; 1 otherwise
	Elem   *Type  // of an array
	Len    int
	Struct *Struct
	size   int
}

// Struct is a type with named fields.
type Struct struct {
	Name   string
	ID     int
	Fields []Field
}

type Field struct {
	Name string
	Type *Type
	at   int // the number of its first scalar
}

var (
	voidType    = &Type{Kind: kVoid}
	samplerType = &Type{Kind: kSampler}

	basics, typeNames = makeTypes()
)

func makeTypes() (basics map[[3]int]*Type, typeNames map[string]*Type) {
	basics = map[[3]int]*Type{}
	typeNames = map[string]*Type{"void": voidType, "sampler2D": samplerType}
	names := map[scalar][2]string{kBool: {"bool", "bvec"}, kInt: {"int", "ivec"}, kUint: {"uint", "uvec"}, kFloat: {"float", "vec"}}
	for k, n := range names {
		for r := 1; r <= 4; r++ {
			t := &Type{Kind: k, Rows: r, Cols: 1, size: r}
			basics[[3]int{int(k), r, 1}] = t
			if r == 1 {
				typeNames[n[0]] = t
			} else {
				typeNames[fmt.Sprint(n[1], r)] = t
			}
		}
	}
	for n := 2; n <= 4; n++ {
		t := &Type{Kind: kFloat, Rows: n, Cols: n, size: n * n}
		basics[[3]int{int(kFloat), n, n}] = t
		typeNames[fmt.Sprint("mat", n)] = t
		typeNames[fmt.Sprintf("mat%dx%d", n, n)] = t
	}
	return
}

func vector(k scalar, n int) *Type { return basics[[3]int{int(k), n, 1}] }

var (
	boolType  = vector(kBool, 1)
	intType   = vector(kInt, 1)
	uintType  = vector(kUint, 1)
	floatType = vector(kFloat, 1)
)

func (t *Type) basic() bool {
	return t.Elem == nil && t.Struct == nil && t.Kind != kVoid && t.Kind != kSampler
}
func (t *Type) isScalar() bool { return t.basic() && t.Rows == 1 }
func (t *Type) isVector() bool { return t.basic() && t.Rows > 1 && t.Cols == 1 }
func (t *Type) isMatrix() bool { return t.basic() && t.Cols > 1 }
func (t *Type) isInt() bool    { return t.basic() && (t.Kind == kInt || t.Kind == kUint) }
func (t *Type) isFloat() bool  { return t.basic() && t.Kind == kFloat }
func (t *Type) isNumber() bool { return t.isInt() || t.isFloat() }

// Size returns how many scalars a value has.
func (t *Type) Size() int { return t.size }

func (t *Type) String() string {
	switch {
	case t.Elem != nil:
		return fmt.Sprintf("%v[%d]", t.Elem, t.Len)
	case t.Struct != nil:
		return t.Struct.Name
	case t.Kind == kVoid:
		return "void"
	case t.Kind == kSampler:
		return "sampler2D"
	case t.Cols > 1:
		return fmt.Sprint("mat", t.Cols)
	}
	name := [...]string{kBool: "bool", kInt: "int", kUint: "uint", kFloat: "float"}[t.Kind]
	if t.Rows == 1 {
		return name
	}
	prefix := [...]string{kBool: "b", kInt: "i", kUint: "u", kFloat: ""}[t.Kind]
	return fmt.Sprint(prefix, "vec", t.Rows)
}

func same(a, b *Type) bool {
	if a == b {
		return true
	}
	if a.Elem != nil && b.Elem != nil {
		return a.Len == b.Len && same(a.Elem, b.Elem)
	}
	return a.Struct != nil && a.Struct == b.Struct
}

func arrayOf(t *Type, n int) *Type { return &Type{Elem: t, Len: n, size: n * t.size} }

// Program is an effect that has been read.
type Program struct {
	Structs []*Struct
	Inputs  []*Var // uniforms and samplers, in the order of the text
	Globals []*Var
	Funcs   []*Func // each before those that call it
	Main    *Func   // mainImage

	work Work
}

type place uint8

const (
	pLocal place = iota
	pParam
	pGlobal
	pInput
)

// Var is a variable.
type Var struct {
	Name  string // what the text calls it, "" for our own
	ID    int
	Type  *Type
	place place
	Init  Expr // of a global one; nil: zero

	constant bool // can't be assigned to
	written  bool // is assigned to after it was made
	out      bool // a parameter that is given back
	in       bool // a parameter that is given
}

// Func is a function.
type Func struct {
	Name   string
	ID     int
	Params []*Var
	Result *Type
	Body   []Stmt

	at      pos
	defined bool
	// effects means that it changes more than its result: parameters or
	// global variables.
	effects bool
	globals bool // it changes global variables
	calls   []*Func
	mark    uint8 // see order
}

// Expr is an expression. It has no side effects.
type Expr interface{ Type() *Type }

type (
	// Lit is a constant: the bits of its scalars. True is all ones.
	Lit struct {
		T *Type
		V []uint32
	}
	Ref    struct{ Var *Var }
	Member struct {
		X Expr
		N int
	}
	// Index is an element of an array or vector, or a matrix's column. I is
	// an int; one that is out of range means the nearest.
	Index struct{ X, I Expr }
	// Swizzle picks from a vector or scalar.
	Swizzle struct {
		X  Expr
		At []uint8
	}
	Unary struct {
		Op opcode // oNeg or oNot (~ and !)
		X  Expr
	}
	// Binary works on each scalar; one side can be a scalar where the other
	// isn't. Its T is of bool for comparisons.
	Binary struct {
		T    *Type
		Op   opcode
		X, Y Expr
	}
	// Mul is a product with a matrix as in linear algebra.
	Mul struct {
		T    *Type
		X, Y Expr
	}
	// Equal reports whether all of two values is equal, or with Not whether
	// anything isn't.
	Equal struct {
		X, Y Expr
		Not  bool
	}
	// Convert changes the kind of each scalar.
	Convert struct {
		T *Type
		X Expr
	}
	// Build puts a value together from the scalars of its arguments, in
	// their order. For an array or struct each is an element or field.
	Build struct {
		T    *Type
		Args []Expr
	}
	// Diagonal is a matrix with X there and zeros elsewhere; if X is a
	// matrix, its part of T, and ones on the diagonal beyond.
	Diagonal struct {
		T *Type
		X Expr
	}
	// Call is one of the language's own functions.
	Call struct {
		T    *Type
		Op   opcode
		Args []Expr
	}
	// Apply calls a function that has no effects.
	Apply struct {
		F    *Func
		Args []Expr
	}
	Choose struct{ If, X, Y Expr }
)

func (e *Lit) Type() *Type    { return e.T }
func (e *Ref) Type() *Type    { return e.Var.Type }
func (e *Member) Type() *Type { return e.X.Type().Struct.Fields[e.N].Type }
func (e *Index) Type() *Type {
	t := e.X.Type()
	if t.Elem != nil {
		return t.Elem
	}
	if t.Cols > 1 {
		return vector(t.Kind, t.Rows)
	}
	return vector(t.Kind, 1)
}
func (e *Swizzle) Type() *Type  { return vector(e.X.Type().Kind, len(e.At)) }
func (e *Unary) Type() *Type    { return e.X.Type() }
func (e *Binary) Type() *Type   { return e.T }
func (e *Mul) Type() *Type      { return e.T }
func (e *Equal) Type() *Type    { return boolType }
func (e *Convert) Type() *Type  { return e.T }
func (e *Build) Type() *Type    { return e.T }
func (e *Diagonal) Type() *Type { return e.T }
func (e *Call) Type() *Type     { return e.T }
func (e *Apply) Type() *Type    { return e.F.Result }
func (e *Choose) Type() *Type   { return e.X.Type() }

// Stmt is a statement.
type Stmt any

type (
	// Declare makes a variable. Without Init it is zero.
	Declare struct {
		Var  *Var
		Init Expr
	}
	// Assign changes To: a Ref, or a Member, Index or Swizzle of one.
	Assign struct{ To, X Expr }
	If     struct {
		Cond       Expr
		Then, Else []Stmt
	}
	// Loop runs Head, ends if Cond isn't true, and runs Body and Next.
	// Continue goes on at Next.
	Loop struct {
		Head []Stmt
		Cond Expr
		Body []Stmt
		Next []Stmt
		Max  int // it runs at most so often
		// Ration is what a turn takes off a pixel's ration on a graphics
		// card, or 0 if that isn't counted. See ration.go.
		Ration int
		Until  *until // or nil
		// Even means that Cond is the same for all pixels, and nothing
		// leaves the loop another way.
		Even bool
	}
	Break    struct{}
	Continue struct{}
	Return   struct{ X Expr } // nil in a void function
	// Perform calls a function with effects. Dst gets the result, if it
	// isn't nil. An argument that is given back is a Ref.
	Perform struct {
		Dst  *Var
		F    *Func
		Args []Expr
	}
)

func zero(t *Type) *Lit { return &Lit{t, make([]uint32, t.size)} }

func bits(f float32) uint32 { return math.Float32bits(f) }

const yes = ^uint32(0) // true

func truth(b bool) uint32 {
	if b {
		return yes
	}
	return 0
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprint(n, " ", what, "s")
}

// each calls f for e and all in it. It stops going deeper where f says so.
func each(e Expr, f func(Expr) bool) {
	if e == nil || !f(e) {
		return
	}
	switch e := e.(type) {
	case *Member:
		each(e.X, f)
	case *Index:
		each(e.X, f)
		each(e.I, f)
	case *Swizzle:
		each(e.X, f)
	case *Unary:
		each(e.X, f)
	case *Binary:
		each(e.X, f)
		each(e.Y, f)
	case *Mul:
		each(e.X, f)
		each(e.Y, f)
	case *Equal:
		each(e.X, f)
		each(e.Y, f)
	case *Convert:
		each(e.X, f)
	case *Build:
		for _, a := range e.Args {
			each(a, f)
		}
	case *Diagonal:
		each(e.X, f)
	case *Call:
		for _, a := range e.Args {
			each(a, f)
		}
	case *Apply:
		for _, a := range e.Args {
			each(a, f)
		}
	case *Choose:
		each(e.If, f)
		each(e.X, f)
		each(e.Y, f)
	}
}

// root returns the variable that an assignment changes.
func root(e Expr) *Var {
	for {
		switch x := e.(type) {
		case *Ref:
			return x.Var
		case *Member:
			e = x.X
		case *Index:
			e = x.X
		case *Swizzle:
			e = x.X
		default:
			return nil
		}
	}
}

// opcode is an operation on scalars, or on more in the second part.
type opcode uint8

const (
	oNone opcode = iota
	oNeg
	oNot
	oAdd
	oSub
	oMul
	oDiv
	oMod // whole numbers' %, floats' mod
	oAnd
	oOr
	oXor
	oShl
	oShr
	oLess
	oLessEq
	oEq
	oNotEq
	oMin
	oMax
	oAbs
	oSign
	oFloor
	oCeil
	oTrunc
	oRound // half to even
	oFract
	oSqrt
	oInvSqrt
	oSin
	oCos
	oTan
	oAsin
	oAcos
	oAtan
	oAtan2
	oExp
	oExp2
	oLog
	oLog2
	oPow
	oStep
	oClamp
	oMix
	oSmooth
	oIsNaN
	oIsInf
	oDx
	oDy
	oSame // the same bits as another kind

	oDot
	oLength
	oNormalize
	oCross
	oAny
	oAll
	oTranspose
	oTexture // sampler, vec2
	oFetch   // sampler, ivec2
	oTexSize // sampler
	numOps
)

func joinTypes(es []Expr) string {
	var b strings.Builder
	for i, e := range es {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(e.Type().String())
	}
	return b.String()
}
