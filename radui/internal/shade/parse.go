package shade

import (
	"fmt"
	"slices"
	"strings"
)

// Compile reads the text of an effect. Samplers are the names of textures that
// it can use without declaring them. An error is an [Error].
func Compile(src string, samplers ...string) (prog *Program, err error) {
	defer func() {
		switch e := recover().(type) {
		case nil:
		case *Error:
			prog, err = nil, e
		default:
			panic(e)
		}
	}()
	p := &parser{prog: &Program{}, funcs: map[string][]*Func{}, ready: map[string]bool{}}
	p.scopes = []map[string]any{{}, {}} // what is there already, and global ones
	for _, v := range []struct {
		name string
		t    *Type
	}{
		{"iResolution", vector(kFloat, 3)}, {"iTime", floatType}, {"iTimeDelta", floatType},
		{"iFrame", intType}, {"iFrameRate", floatType}, {"iMouse", vector(kFloat, 4)},
	} {
		p.scopes[0][v.name] = p.newVar(v.name, v.t, pInput)
	}
	for _, s := range samplers {
		p.scopes[0][s] = p.newVar(s, samplerType, pInput)
	}
	p.scopes[0]["gl_FragCoord"] = p.newVar("gl_FragCoord", vector(kFloat, 4), pInput)
	p.ts = preprocess(lex(src))
	for p.peek().kind != tEOF {
		p.external()
	}
	p.finish()
	p.prog.ration()
	return p.prog, nil
}

// ValidName reports whether a texture can have this name.
func ValidName(s string) bool {
	if s == "" || !isLetter(s[0]) || strings.HasPrefix(s, "gl_") || reserved[s] || typeNames[s] != nil || s == "mainImage" {
		return false
	}
	switch s {
	case "iResolution", "iTime", "iTimeDelta", "iFrame", "iFrameRate", "iMouse":
		return false
	}
	return strings.IndexFunc(s, func(c rune) bool { return c > 127 || !isLetter(byte(c)) && !isDigit(byte(c)) }) < 0
}

type parser struct {
	ts     []token
	at     int
	prog   *Program
	scopes []map[string]any // of *Var and *Type
	funcs  map[string][]*Func
	own    []*Func         // of the prelude
	ready  map[string]bool // functions of the prelude that are in, by name and type
	block  *[]Stmt         // where statements go
	fn     *Func           // that is being read
	loops  int             // around this place
	depth  int
	vars   int
}

func (p *parser) peek() token { return p.ts[p.at] }

func (p *parser) ahead(n int) token { return p.ts[min(p.at+n, len(p.ts)-1)] }

func (p *parser) next() token {
	t := p.ts[p.at]
	if t.kind != tEOF {
		p.at++
	}
	return t
}

func (p *parser) is(text string) bool {
	t := p.peek()
	return t.text == text && (t.kind == tOp || t.kind == tName)
}

func (p *parser) take(text string) bool {
	if p.is(text) {
		p.at++
		return true
	}
	return false
}

func (t token) String() string {
	if t.kind == tEOF {
		return "the end of the text"
	}
	return fmt.Sprintf("%q", t.text)
}

func (p *parser) want(text string) token {
	t := p.peek()
	if !p.take(text) {
		if p.at > 0 && (text == ";" || text == ")") {
			// The mistake is most likely where the last token ends.
			l := p.ts[p.at-1]
			pos{l.line, l.col + len(l.text)}.fail("%q is missing before %v", text, t)
		}
		t.fail("there should be %q instead of %v", text, t)
	}
	return t
}

func (p *parser) name(what string) token {
	t := p.next()
	if t.kind != tName {
		t.fail("there should be the name of %s instead of %v", what, t)
	}
	if reserved[t.text] || typeNames[t.text] != nil {
		t.fail("%q can't be the name of %s, since it has a meaning in the language", t.text, what)
	}
	return t
}

func (p *parser) nest() func() {
	if p.depth++; p.depth > maxNested {
		p.peek().fail("too many brackets or blocks inside each other")
	}
	return func() { p.depth-- }
}

func (p *parser) newVar(name string, t *Type, where place) *Var {
	p.vars++
	return &Var{Name: name, ID: p.vars, Type: t, place: where}
}

// maxVar is how many scalars a variable can have.
const maxVar = 4096

func (p *parser) declare(t token, v *Var) {
	s := p.scopes[len(p.scopes)-1]
	if _, there := s[t.text]; there {
		t.fail("%s is there already", t.text)
	}
	if v.Type.size > maxVar {
		t.fail("%s is too large: %d numbers, and %d are the most", t.text, v.Type.size, maxVar)
	}
	s[t.text] = v
}

func (p *parser) lookup(name string) any {
	for i := len(p.scopes) - 1; i >= 0; i-- {
		if x, ok := p.scopes[i][name]; ok {
			return x
		}
	}
	return nil
}

func (p *parser) scope() func() {
	p.scopes = append(p.scopes, map[string]any{})
	return func() { p.scopes = p.scopes[:len(p.scopes)-1] }
}

var reserved = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`const uniform in out inout struct if else for while do switch case default
		break continue return discard true false layout precision highp mediump lowp flat smooth centroid invariant
		attribute varying buffer shared volatile`) {
		reserved[w] = true
	}
}

// missing are types that other kinds of GLSL have.
var missing = map[string]string{
	"double": "there is no double here: use float", "half": "there is no half here: use float",
	"float2": "that is HLSL: write vec2", "float3": "that is HLSL: write vec3", "float4": "that is HLSL: write vec4",
	"samplerCube": "there are only textures with two sides: use sampler2D", "sampler3D": "there are only textures with two sides: use sampler2D",
	"mat2x3": "only square matrices are there: mat2, mat3 and mat4", "mat3x2": "only square matrices are there: mat2, mat3 and mat4",
	"mat2x4": "only square matrices are there: mat2, mat3 and mat4", "mat4x2": "only square matrices are there: mat2, mat3 and mat4",
	"mat3x4": "only square matrices are there: mat2, mat3 and mat4", "mat4x3": "only square matrices are there: mat2, mat3 and mat4",
}

// typeAt returns the type that the name t means, or nil.
func (p *parser) typeAt(t token) *Type {
	if t.kind != tName {
		return nil
	}
	if ty := typeNames[t.text]; ty != nil {
		return ty
	}
	ty, _ := p.lookup(t.text).(*Type)
	return ty
}

type qualifiers struct{ constant, uniform, in, out bool }

func (p *parser) qualifiers() (q qualifiers) {
	for {
		switch t := p.peek(); t.text {
		case "const":
			q.constant = true
		case "uniform":
			q.uniform = true
		case "in":
			q.in = true
		case "out":
			q.out = true
		case "inout":
			q.in, q.out = true, true
		case "highp", "mediump", "lowp":
		case "layout", "flat", "smooth", "centroid", "varying", "attribute", "buffer", "shared", "volatile", "invariant":
			t.fail("%s has no use here: an effect gets its values as uniforms, and its place in mainImage", t.text)
		default:
			return q
		}
		p.at++
	}
}

func (p *parser) wantType() *Type {
	t := p.peek()
	if t.text == "struct" {
		return p.structure()
	}
	ty := p.typeAt(t)
	if ty == nil {
		if hint := missing[t.text]; hint != "" {
			t.fail("%s", hint)
		}
		t.fail("%v is no type", t)
	}
	p.at++
	return p.arrayTail(ty, t)
}

// arrayTail reads the [n] after a type or name. A length that is left out
// is -1 until the value is there.
func (p *parser) arrayTail(t *Type, at token) *Type {
	var lens []int
	for p.take("[") {
		n := -1
		if !p.is("]") {
			n = p.length()
		}
		p.want("]")
		lens = append(lens, n)
	}
	for i := len(lens) - 1; i >= 0; i-- {
		if t.Kind == kVoid && t.basicKind() || t.Kind == kSampler {
			at.fail("there are no arrays of %v", t)
		}
		if n := lens[i]; n > 0 && n*t.size > maxVar || t.size < 0 {
			at.fail("this array is too large: %d numbers are the most", maxVar)
		}
		t = arrayOf(t, lens[i])
	}
	return t
}

func (t *Type) basicKind() bool { return t.Elem == nil && t.Struct == nil }

func (p *parser) length() int {
	at := p.peek()
	e := p.constant(p.ternary, "the length of an array")
	if !e.T.isScalar() || !e.T.isInt() || int32(e.V[0]) <= 0 || e.V[0] > maxVar {
		at.fail("the length of an array is a whole number from 1 to %d", maxVar)
	}
	return int(e.V[0])
}

// constant reads an expression that has to be a constant.
func (p *parser) constant(read func() Expr, what string) *Lit {
	at := p.peek()
	var stmts []Stmt
	old := p.block
	p.block = &stmts
	e := read()
	p.block = old
	c, ok := e.(*Lit)
	if !ok || len(stmts) > 0 {
		at.fail("%s has to be a constant", what)
	}
	return c
}

func (p *parser) structure() *Type {
	defer p.nest()()
	p.want("struct")
	s := &Struct{ID: len(p.prog.Structs)}
	var name token
	if !p.is("{") {
		name = p.name("a struct")
		s.Name = name.text
	}
	t := &Type{Struct: s}
	p.want("{")
	for !p.take("}") {
		p.qualifiers()
		ft := p.wantType()
		for {
			f := p.name("a field")
			ty := p.arrayTail(ft, f)
			if ty.Kind == kSampler || ty.Kind == kVoid && ty.basicKind() || ty.size < 0 {
				f.fail("a field can't be of type %v", ty)
			}
			for _, o := range s.Fields {
				if o.Name == f.text {
					f.fail("the field %s is there already", f.text)
				}
			}
			s.Fields = append(s.Fields, Field{f.text, ty, t.size})
			if t.size += ty.size; t.size > maxVar {
				f.fail("this struct is too large: %d numbers are the most", maxVar)
			}
			if !p.take(",") {
				break
			}
		}
		p.want(";")
	}
	if len(s.Fields) == 0 {
		p.peek().fail("a struct needs a field")
	}
	p.prog.Structs = append(p.prog.Structs, s)
	if s.Name != "" {
		sc := p.scopes[len(p.scopes)-1]
		if _, there := sc[s.Name]; there {
			name.fail("%s is there already", s.Name)
		}
		sc[s.Name] = t
	}
	return t
}

// external reads something outside of functions.
func (p *parser) external() {
	if p.take(";") {
		return
	}
	if p.take("precision") {
		p.qualifiers()
		p.wantType()
		p.want(";")
		return
	}
	start := p.peek()
	q := p.qualifiers()
	t := p.wantType()
	if p.take(";") {
		return // a struct
	}
	if p.ahead(1).text == "(" && !q.uniform {
		p.function(t)
		return
	}
	if q.in || q.out {
		start.fail("in and out have no use here: an effect gets its values as uniforms, and gives its colour in mainImage")
	}
	if q.uniform {
		p.uniforms(t)
		return
	}
	var stmts []Stmt
	p.block = &stmts
	p.declarators(t, q, pGlobal)
	p.block = nil
	for _, s := range stmts {
		d, ok := s.(*Declare)
		if !ok || d.Var.place != pGlobal {
			start.fail("the value of a global variable can't have side effects")
		}
	}
}

func (p *parser) uniforms(t *Type) {
	for {
		n := p.name("a uniform")
		if p.is("[") || t.Elem != nil {
			n.fail("a uniform can't be an array: give the numbers as a sampler2D and read them with texelFetch")
		}
		if t.Struct != nil || t.Kind == kVoid {
			n.fail("a uniform can't be of type %v", t)
		}
		if v, ok := p.scopes[0][n.text].(*Var); ok {
			// The text may declare what is there anyway.
			if v.Type != t {
				n.fail("%s is a %v", n.text, v.Type)
			}
		} else {
			v := p.newVar(n.text, t, pInput)
			p.declare(n, v)
		}
		if p.is("=") {
			p.peek().fail("a uniform gets its value from the app")
		}
		if !p.take(",") {
			break
		}
	}
	p.want(";")
}

// declarators reads the names and values after a type, up to the semicolon.
func (p *parser) declarators(base *Type, q qualifiers, where place) {
	for {
		n := p.name("a variable")
		t := p.arrayTail(base, n)
		if t.Kind == kSampler {
			n.fail("a sampler2D can only be a uniform or a parameter")
		}
		if t == voidType {
			n.fail("a variable can't be void")
		}
		var init Expr
		if p.take("=") {
			at := p.peek()
			init = p.assignment()
			if t.Elem != nil && init.Type().Elem != nil {
				t = fitLength(t, init.Type())
			}
			init = p.coerce(init, t, at)
		} else if q.constant {
			n.fail("the constant %s needs a value", n.text)
		}
		if unknownLength(t) {
			n.fail("the array %s needs a length", n.text)
		}
		v := p.newVar(n.text, t, where)
		p.declare(n, v)
		c, isConst := init.(*Lit)
		if q.constant {
			v.constant = true
			if isConst {
				v.Init = c // see reference
			}
		}
		switch {
		case where == pGlobal:
			each(init, func(e Expr) bool {
				if a, ok := e.(*Apply); ok {
					n.fail("the value of a global variable can't call %s", a.F.Name)
				}
				return true
			})
			v.Init = init
			p.prog.Globals = append(p.prog.Globals, v)
			p.emit(&Declare{Var: v})
		case !(v.constant && isConst && t.basic()):
			p.emit(&Declare{v, init})
		}
		if !p.take(",") {
			break
		}
	}
	p.want(";")
}

func unknownLength(t *Type) bool {
	for ; t.Elem != nil; t = t.Elem {
		if t.Len < 0 {
			return true
		}
	}
	return false
}

// fitLength fills in lengths that were left out.
func fitLength(t, from *Type) *Type {
	if t.Elem == nil || from.Elem == nil {
		return t
	}
	n := t.Len
	if n < 0 {
		n = from.Len
	}
	return arrayOf(fitLength(t.Elem, from.Elem), n)
}

func (p *parser) emit(s Stmt) { *p.block = append(*p.block, s) }

func (p *parser) function(result *Type) {
	n := p.next()
	if n.kind != tName || reserved[n.text] || typeNames[n.text] != nil {
		n.fail("%v can't be the name of a function", n)
	}
	if v := p.lookup(n.text); v != nil {
		n.fail("%s is there already", n.text)
	}
	if result.Kind == kSampler || unknownLength(result) {
		n.fail("a function can't return %v", result)
	}
	f := &Func{Name: n.text, Result: result, at: n.pos}
	p.want("(")
	leave := p.scope()
	defer leave()
	var names []token
	if p.take("void") {
		p.want(")")
	} else {
		for !p.take(")") {
			if len(f.Params) > 0 {
				p.want(",")
			}
			q := p.qualifiers()
			if q.uniform {
				p.peek().fail("a parameter can't be a uniform")
			}
			t := p.wantType()
			v := p.newVar("", t, pParam)
			v.in, v.out, v.constant = q.in || !q.out, q.out, q.constant
			at := p.peek()
			if at.kind == tName {
				at = p.name("a parameter")
				v.Name = at.text
				v.Type = p.arrayTail(t, at)
				p.declare(at, v)
			}
			if v.Type == voidType || unknownLength(v.Type) || v.Type.Kind == kSampler && v.out {
				at.fail("a parameter can't be of this type")
			}
			f.effects = f.effects || v.out
			f.Params = append(f.Params, v)
			names = append(names, at)
		}
	}
	for _, o := range p.funcs[n.text] {
		if !slices.EqualFunc(o.Params, f.Params, func(a, b *Var) bool { return same(a.Type, b.Type) }) {
			continue
		}
		if o.defined && !p.is(";") {
			n.fail("%s with these parameters is there already", n.text)
		}
		if !same(o.Result, f.Result) || !slices.EqualFunc(o.Params, f.Params, func(a, b *Var) bool { return a.in == b.in && a.out == b.out }) {
			n.fail("%s was announced differently before", n.text)
		}
		o.Params, o.at = f.Params, f.at
		f = o
		break
	}
	if !slices.Contains(p.funcs[n.text], f) {
		f.ID = len(p.prog.Funcs)
		p.prog.Funcs = append(p.prog.Funcs, f)
		p.funcs[n.text] = append(p.funcs[n.text], f)
	}
	if p.take(";") {
		// What it does isn't known yet when it is called.
		f.effects, f.globals = true, true
		return
	}
	f.defined = true
	p.fn, p.loops = f, 0
	p.block = &f.Body
	p.want("{")
	p.statements()
	p.block, p.fn = nil, nil
	if result != voidType && !returns(f.Body) {
		if !returnsAnywhere(f.Body) {
			n.fail("%s returns nothing, and should return a %v", n.text, result)
		}
		// GLSL leaves open what comes back then.
		f.Body = append(f.Body, &Return{zero(result)})
	}
	if n.text == "mainImage" {
		v4, v2 := vector(kFloat, 4), vector(kFloat, 2)
		if len(f.Params) != 2 || f.Params[0].Type != v4 || !f.Params[0].out || f.Params[1].Type != v2 || f.Params[1].out || result != voidType {
			n.fail("mainImage has to be: void mainImage(out vec4 color, in vec2 pos)")
		}
		p.prog.Main = f
	}
}

// returns reports whether a block always ends with a return.
func returns(b []Stmt) bool {
	for _, s := range b {
		switch s := s.(type) {
		case *Return:
			return true
		case *If:
			if returns(s.Then) && returns(s.Else) {
				return true
			}
		}
	}
	return false
}

// statements reads up to the closing bracket.
func (p *parser) statements() {
	for !p.take("}") {
		if p.peek().kind == tEOF {
			p.peek().fail("a %q is missing at the end", "}")
		}
		p.statement()
	}
}

// inBlock has the statements that f makes go to a new block.
func (p *parser) inBlock(f func()) []Stmt {
	var b []Stmt
	old := p.block
	p.block = &b
	f()
	p.block = old
	return b
}

func (p *parser) statement() {
	defer p.nest()()
	t := p.peek()
	switch t.text {
	case ";":
		p.at++
		return
	case "{":
		p.at++
		defer p.scope()()
		p.statements()
		return
	case "if":
		p.at++
		p.want("(")
		c := p.condition()
		p.want(")")
		s := &If{Cond: c}
		body := func() {
			defer p.scope()()
			p.statement()
		}
		s.Then = p.inBlock(body)
		if p.take("else") {
			s.Else = p.inBlock(body)
		}
		if l, ok := c.(*Lit); ok {
			// A setting that is a constant. What isn't used costs nothing.
			b := s.Then
			if l.V[0] == 0 {
				b = s.Else
			}
			*p.block = append(*p.block, b...)
			return
		}
		p.emit(s)
		return
	case "for":
		p.loop()
		return
	case "while", "do":
		t.fail("%s isn't there, since nothing says how often it runs. Write for (int i = 0; i < 100; i++) { if (!(...)) break; ... }", t.text)
	case "switch":
		t.fail("switch isn't there: use if and else")
	case "discard":
		t.fail("discard isn't there, since each pixel gets a colour: return one that is black or transparent")
	case "break", "continue":
		p.at++
		if p.loops == 0 {
			t.fail("%s outside of a loop", t.text)
		}
		if t.text == "break" {
			p.emit(&Break{})
		} else {
			p.emit(&Continue{})
		}
		p.want(";")
		return
	case "return":
		p.at++
		r := &Return{}
		if !p.is(";") {
			at := p.peek()
			e := p.expression()
			if p.fn.Result == voidType {
				at.fail("%s is void and can't return a value", p.fn.Name)
			}
			r.X = p.coerce(e, p.fn.Result, at)
		} else if p.fn.Result != voidType {
			t.fail("%s has to return a %v", p.fn.Name, p.fn.Result)
		}
		p.want(";")
		p.emit(r)
		return
	}
	if p.declares() {
		p.declaration()
		return
	}
	p.discard(p.expression())
	p.want(";")
}

// declares reports whether a declaration comes.
func (p *parser) declares() bool {
	switch t := p.peek(); t.text {
	case "const", "highp", "mediump", "lowp", "struct":
		return true
	default:
		if missing[t.text] != "" && p.lookup(t.text) == nil && p.funcs[t.text] == nil {
			return true
		}
		if p.typeAt(t) == nil {
			return false
		}
	}
	if p.ahead(1).text != "[" {
		return p.ahead(1).text != "("
	}
	for i := 1; ; i++ { // float[2](...) is a value
		switch t := p.ahead(i); {
		case t.kind == tEOF || t.text == ";":
			return true
		case t.text == "]" && p.ahead(i+1).text != "[":
			return p.ahead(i+1).text != "("
		}
	}
}

func (p *parser) declaration() {
	q := p.qualifiers()
	t := p.wantType()
	if p.take(";") {
		return
	}
	p.declarators(t, q, pLocal)
}

// discard drops the value of an expression that is a statement.
func (p *parser) discard(e Expr) {
	// i++ keeps the old value for nobody.
	r, ok := e.(*Ref)
	if b := *p.block; ok && len(b) >= 2 {
		if d, ok := b[len(b)-2].(*Declare); ok && d.Var == r.Var && r.Var.Name == "" {
			if _, ok := b[len(b)-1].(*Assign); ok {
				*p.block = append(b[:len(b)-2], b[len(b)-1])
			}
		}
	}
}

func (p *parser) condition() Expr {
	at := p.peek()
	c := p.expression()
	if c.Type() != boolType {
		at.fail("a condition has to be a bool, and this is a %v", c.Type())
	}
	return c
}

func (p *parser) loop() {
	at := p.next()
	p.want("(")
	defer p.scope()()
	from := len(*p.block)
	if !p.take(";") {
		if p.declares() {
			p.declaration()
		} else {
			p.discard(p.expression())
			p.want(";")
		}
	}
	start := (*p.block)[from:]
	l := &Loop{Cond: &Lit{boolType, []uint32{yes}}}
	if !p.is(";") {
		l.Head = p.inBlock(func() { l.Cond = p.condition() })
	}
	p.want(";")
	if !p.is(")") {
		l.Next = p.inBlock(func() { p.discard(p.expression()) })
	}
	p.want(")")
	p.loops++
	l.Body = p.inBlock(func() {
		defer p.scope()()
		p.statement()
	})
	p.loops--
	p.limit(l, start, at)
	if l.Max == 0 {
		return
	}
	p.emit(l)
}
