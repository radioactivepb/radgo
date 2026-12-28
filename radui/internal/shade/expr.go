package shade

import (
	"slices"
	"strings"
)

// Expressions are turned into trees without side effects as they are read.
// What has one goes to the current block as a statement. GLSL works from left
// to right, so whatever was read before such a statement and could be changed
// by it is kept in a variable of our own first: see keep.

// expression reads one with commas.
func (p *parser) expression() Expr {
	e := p.assignment()
	for p.take(",") {
		p.discard(e)
		e = p.assignment()
	}
	return e
}

// temp stores e in a new variable at a place of the current block.
func (p *parser) temp(e Expr, at int) *Ref {
	v := p.newVar("", e.Type(), pLocal)
	*p.block = slices.Insert(*p.block, at, Stmt(&Declare{v, e}))
	return &Ref{v}
}

// fixed reports whether no statement can change what e is.
func fixed(e Expr) bool {
	switch e := e.(type) {
	case *Lit:
		return true
	case *Ref:
		return e.Var.place == pInput || e.Var.constant || e.Var.Name == "" && e.Var.place == pLocal && !e.Var.written
	}
	return false
}

// keep makes sure that the values es are those that they had when the block
// had n statements.
func (p *parser) keep(n int, es ...*Expr) {
	if len(*p.block) == n {
		return
	}
	for _, e := range es {
		if (*e).Type() != voidType && !fixed(*e) {
			*e = p.temp(*e, n)
			n++
		}
	}
}

// keepPlace is keep for something that is assigned to: only the numbers
// in its brackets have to stay.
func (p *parser) keepPlace(n int, e Expr) Expr {
	switch x := e.(type) {
	case *Member:
		return &Member{p.keepPlace(n, x.X), x.N}
	case *Swizzle:
		return &Swizzle{p.keepPlace(n, x.X), x.At}
	case *Index:
		i := x.I
		had := len(*p.block)
		p.keep(n, &i)
		return &Index{p.keepPlace(n+len(*p.block)-had, x.X), i}
	}
	return e
}

var assignOps = map[string]string{"=": "", "+=": "+", "-=": "-", "*=": "*", "/=": "/", "%=": "%", "&=": "&", "|=": "|", "^=": "^", "<<=": "<<", ">>=": ">>"}

func (p *parser) assignment() Expr {
	defer p.nest()()
	at := p.peek()
	l := p.ternary()
	t := p.peek()
	op, ok := assignOps[t.text]
	if !ok || t.kind != tOp {
		return l
	}
	p.at++
	p.changes(l, at)
	n := len(*p.block)
	from := p.peek()
	r := p.assignment()
	l = p.keepPlace(n, l)
	if op != "" {
		if len(*p.block) > n {
			// a += f() adds to what a was before.
			old := l
			p.keep(n, &old)
			r = p.binary(op, old, r, t)
		} else {
			r = p.binary(op, l, r, t)
		}
	}
	p.emit(&Assign{l, p.coerce(r, l.Type(), from)})
	return l
}

// changes checks that something can be assigned to, and notes that it is.
func (p *parser) changes(e Expr, at token) {
	for x := e; ; {
		switch y := x.(type) {
		case *Swizzle:
			for i, a := range y.At {
				if slices.Contains(y.At[:i], a) {
					at.fail("the same part can't be assigned to twice")
				}
			}
			x = y.X
			continue
		case *Member:
			x = y.X
			continue
		case *Index:
			x = y.X
			continue
		}
		break
	}
	v := root(e)
	switch {
	case v == nil:
		at.fail("this can't be assigned to")
	case v.place == pInput:
		at.fail("%s comes from outside and can't be changed", v.Name)
	case v.constant:
		at.fail("%s is a constant", v.Name)
	}
	v.written = true
	if v.place == pGlobal && p.fn != nil {
		p.fn.effects, p.fn.globals = true, true
	}
}

// apart reads something that isn't always worked out: its statements are
// returned and not emitted.
func (p *parser) apart(read func() Expr) (e Expr, b []Stmt) {
	b = p.inBlock(func() { e = read() })
	return
}

func (p *parser) ternary() Expr {
	at := p.peek()
	c := p.binaries(0)
	if !p.is("?") {
		return c
	}
	defer p.nest()()
	p.at++
	if c.Type() != boolType {
		at.fail("what stands before ? has to be a bool, and this is a %v", c.Type())
	}
	xAt := p.peek()
	x, xs := p.apart(p.expression)
	p.want(":")
	yAt := p.peek()
	y, ys := p.apart(p.assignment)
	if x.Type() == voidType && y.Type() == voidType {
		if len(xs)+len(ys) > 0 {
			p.emit(&If{c, xs, ys})
		}
		return zero(voidType)
	}
	if !same(x.Type(), y.Type()) {
		if converts(x.Type(), y.Type()) {
			x = p.coerce(x, y.Type(), xAt)
		} else {
			y = p.coerce(y, x.Type(), yAt)
		}
	}
	if x.Type().Kind == kSampler {
		at.fail("a sampler2D can't be chosen with ?")
	}
	if l, ok := c.(*Lit); ok {
		if l.V[0] == 0 {
			x, xs = y, ys
		}
		*p.block = append(*p.block, xs...)
		return x
	}
	if len(xs)+len(ys) == 0 {
		return &Choose{c, x, y}
	}
	v := p.newVar("", x.Type(), pLocal)
	v.written = true
	r := &Ref{v}
	p.emit(&Declare{Var: v})
	p.emit(&If{c, append(xs, &Assign{r, x}), append(ys, &Assign{r, y})})
	return r
}

var levels = [][]string{{"||"}, {"^^"}, {"&&"}, {"|"}, {"^"}, {"&"}, {"==", "!="}, {"<", ">", "<=", ">="}, {"<<", ">>"}, {"+", "-"}, {"*", "/", "%"}}

func (p *parser) binaries(level int) Expr {
	if level == len(levels) {
		return p.unary()
	}
	x := p.binaries(level + 1)
	for {
		t := p.peek()
		if t.kind != tOp || !slices.Contains(levels[level], t.text) {
			return x
		}
		p.at++
		next := func() Expr { return p.binaries(level + 1) }
		if t.text != "||" && t.text != "&&" {
			n := len(*p.block)
			y := next()
			p.keep(n, &x)
			x = p.binary(t.text, x, y, t)
			continue
		}
		y, ys := p.apart(next)
		if x.Type() != boolType || y.Type() != boolType {
			t.fail("%s takes two bools, not %v and %v", t.text, x.Type(), y.Type())
		}
		if l, ok := x.(*Lit); ok {
			if (l.V[0] != 0) == (t.text == "&&") {
				*p.block = append(*p.block, ys...)
				x = y
			}
			continue
		}
		if len(ys) == 0 {
			op := oAnd
			if t.text == "||" {
				op = oOr
			}
			x = p.fold(&Binary{boolType, op, x, y}, x, y)
			continue
		}
		v := p.newVar("", boolType, pLocal)
		v.written = true
		r := &Ref{v}
		p.emit(&Declare{v, x})
		s := &If{Cond: r}
		ys = append(ys, &Assign{r, y})
		if t.text == "&&" {
			s.Then = ys
		} else {
			s.Else = ys
		}
		p.emit(s)
		x = r
	}
}

// converts reports whether a value of type from is taken where to is needed:
// whole numbers for floats.
func converts(from, to *Type) bool {
	return from.isInt() && to.isFloat() && from.Rows == to.Rows && from.Cols == to.Cols
}

func (p *parser) coerce(e Expr, t *Type, at token) Expr {
	from := e.Type()
	if same(from, t) {
		return e
	}
	if !converts(from, t) {
		hint := ""
		if t.basic() && from.basic() && t.Rows == from.Rows && t.Cols == from.Cols {
			hint = " Write " + t.String() + "(...) to convert it."
		}
		if from == voidType {
			at.fail("there should be a %v, and this has no value", t)
		}
		at.fail("there should be a %v, and this is a %v.%s", t, from, hint)
	}
	return p.convert(e, t.Kind)
}

// convert changes the kind of a value.
func (p *parser) convert(e Expr, k scalar) Expr {
	t := e.Type()
	if t.Kind == k {
		return e
	}
	return p.fold(&Convert{vector(k, t.Rows), e}, e)
}

var opcodes = map[string]opcode{
	"+": oAdd, "-": oSub, "*": oMul, "/": oDiv, "%": oMod, "&": oAnd, "|": oOr, "^": oXor, "<<": oShl, ">>": oShr,
	"<": oLess, "<=": oLessEq, ">": oLess, ">=": oLessEq,
}

func (p *parser) binary(op string, x, y Expr, at token) Expr {
	a, b := x.Type(), y.Type()
	bad := func() {
		if a.isVector() && b.isVector() && a.Rows != b.Rows {
			at.fail("%s needs two values of the same size, not %v and %v", op, a, b)
		}
		at.fail("%s can't be used with %v and %v", op, a, b)
	}
	if op == "==" || op == "!=" {
		if !same(a, b) {
			if converts(a, b) {
				x = p.convert(x, kFloat)
			} else if converts(b, a) {
				y = p.convert(y, kFloat)
			} else {
				bad()
			}
		}
		if a.Kind == kSampler || a == voidType {
			bad()
		}
		return p.fold(&Equal{x, y, op == "!="}, x, y)
	}
	if op == "^^" {
		if a != boolType || b != boolType {
			bad()
		}
		return p.fold(&Binary{boolType, oXor, x, y}, x, y)
	}
	if !a.isNumber() || !b.isNumber() {
		bad()
	}
	code := opcodes[op]
	if code == oShl || code == oShr {
		if !a.isInt() || !b.isInt() || b.Rows != 1 && b.Rows != a.Rows {
			bad()
		}
		if b.Kind != a.Kind {
			y = p.convert(y, a.Kind)
		}
		return p.fold(&Binary{a, code, x, y}, x, y)
	}
	if a.Kind != b.Kind {
		switch {
		case a.isFloat():
			y = p.convert(y, kFloat)
		case b.isFloat():
			x = p.convert(x, kFloat)
		default:
			// 1 is meant as 1u beside a uint.
			if _, ok := y.(*Lit); ok {
				y = p.convert(y, a.Kind)
			} else if _, ok := x.(*Lit); ok {
				x = p.convert(x, b.Kind)
			} else {
				bad()
			}
		}
		a, b = x.Type(), y.Type()
	}
	switch code {
	case oMod, oAnd, oOr, oXor:
		if !a.isInt() {
			if op == "%" {
				at.fail("%% is for whole numbers: use mod(x, y)")
			}
			bad()
		}
	case oLess, oLessEq:
		if !a.isScalar() || !b.isScalar() {
			at.fail("%s compares single numbers: use lessThan and the like for vectors", op)
		}
		if op[0] == '>' {
			x, y = y, x
		}
		return p.fold(&Binary{boolType, code, x, y}, x, y)
	case oMul:
		var t *Type
		switch {
		case a.isMatrix() && b.isMatrix() && a == b:
			t = a
		case a.isMatrix() && b.isVector() && a.Cols == b.Rows:
			t = b
		case a.isVector() && b.isMatrix() && a.Rows == b.Rows:
			t = a
		case (a.isMatrix() || b.isMatrix()) && !a.isScalar() && !b.isScalar():
			bad()
		}
		if t != nil {
			return p.fold(&Mul{t, x, y}, x, y)
		}
	}
	t := a
	if a.isScalar() {
		t = b
	} else if !b.isScalar() && a != b {
		bad()
	}
	return p.fold(&Binary{t, code, x, y}, x, y)
}

func (p *parser) unary() Expr {
	t := p.peek()
	if t.kind != tOp {
		return p.postfix()
	}
	defer p.nest()()
	switch t.text {
	case "+", "-", "!", "~":
		p.at++
		x := p.unary()
		ty := x.Type()
		op := oNot
		ok := false
		switch t.text {
		case "+":
			if ty.isNumber() {
				return x
			}
		case "-":
			op, ok = oNeg, ty.isNumber()
		case "!":
			ok = ty == boolType
		case "~":
			ok = ty.isInt()
		}
		if !ok {
			t.fail("%s can't be used with %v", t.text, ty)
		}
		return p.fold(&Unary{op, x}, x)
	case "++", "--":
		p.at++
		x := p.unary()
		p.step(x, t)
		return x
	}
	return p.postfix()
}

// step adds or subtracts one.
func (p *parser) step(x Expr, t token) {
	p.changes(x, t)
	ty := x.Type()
	if !ty.isNumber() {
		t.fail("%s can't be used with %v", t.text, ty)
	}
	one := &Lit{vector(ty.Kind, 1), []uint32{1}}
	if ty.isFloat() {
		one.V[0] = bits(1)
	}
	op := oAdd
	if t.text == "--" {
		op = oSub
	}
	p.emit(&Assign{x, &Binary{ty, op, x, one}})
}

func (p *parser) postfix() Expr {
	x := p.primary()
	for {
		t := p.peek()
		if t.kind != tOp {
			return x
		}
		switch t.text {
		case "[":
			p.at++
			n := len(*p.block)
			at := p.peek()
			i := p.expression()
			before := x
			p.keep(n, &x)
			if x != before && root(before) != nil {
				// It may be assigned to: only what is in brackets stays.
				x = before
			}
			p.want("]")
			x = p.index(x, i, at)
		case ".":
			p.at++
			x = p.member(x, p.next())
		case "++", "--":
			p.at++
			old := p.temp(x, len(*p.block))
			p.step(x, t)
			x = old
		default:
			return x
		}
	}
}

func (p *parser) index(x, i Expr, at token) Expr {
	t := x.Type()
	n := t.Len
	if t.Elem == nil {
		n = t.Rows
		if t.isMatrix() {
			n = t.Cols
		} else if !t.isVector() {
			at.fail("a %v has no elements", t)
		}
	}
	if !i.Type().isScalar() || !i.Type().isInt() {
		at.fail("the number of an element is an int, and this is a %v", i.Type())
	}
	i = p.convert(i, kInt)
	l, ok := i.(*Lit)
	if !ok {
		return &Index{x, i}
	}
	k := int(int32(l.V[0]))
	if k < 0 || k >= n {
		at.fail("there is no element %d: a %v has %d, and the first is 0", k, t, n)
	}
	e := &Index{x, i}
	size := e.Type().size
	if c := constantOf(x); c != nil {
		return &Lit{e.Type(), c.V[k*size:][:size]}
	}
	return e
}

// constantOf returns the value of a constant, also of one that has a variable.
func constantOf(e Expr) *Lit {
	switch e := e.(type) {
	case *Lit:
		return e
	case *Ref:
		if e.Var.constant {
			l, _ := e.Var.Init.(*Lit)
			return l
		}
	}
	return nil
}

func (p *parser) member(x Expr, n token) Expr {
	t := x.Type()
	if n.kind != tName {
		n.fail("there should be a name after the point instead of %v", n)
	}
	if t.Struct != nil {
		for i, f := range t.Struct.Fields {
			if f.Name == n.text {
				if c := constantOf(x); c != nil {
					return &Lit{f.Type, c.V[f.at:][:f.Type.size]}
				}
				return &Member{x, i}
			}
		}
		n.fail("%v has no field %s", t, n.text)
	}
	if t.Elem != nil {
		if n.text == "length" && p.take("(") {
			p.want(")")
			return &Lit{intType, []uint32{uint32(t.Len)}}
		}
		n.fail("an array has no field %s", n.text)
	}
	if !t.isVector() && !t.isScalar() {
		n.fail("a %v has no part %s", t, n.text)
	}
	at := make([]uint8, 0, 4)
	for _, set := range []string{"xyzw", "rgba", "stpq"} {
		at = at[:0]
		for _, c := range n.text {
			if i := strings.IndexRune(set, c); i >= 0 {
				at = append(at, uint8(i))
			}
		}
		if len(at) == len(n.text) {
			break
		}
	}
	if len(at) != len(n.text) || len(at) > 4 {
		n.fail("a %v has no part %s", t, n.text)
	}
	for _, i := range at {
		if int(i) >= t.Rows {
			n.fail("a %v has no part %s", t, n.text)
		}
	}
	return swizzle(x, at)
}

func swizzle(x Expr, at []uint8) Expr {
	n := x.Type().Rows
	if len(at) == n && slices.Equal(at, []uint8{0, 1, 2, 3}[:n]) {
		return x
	}
	switch s := x.(type) {
	case *Swizzle:
		var a []uint8
		for _, i := range at {
			a = append(a, s.At[i])
		}
		return swizzle(s.X, a)
	case *Lit:
		l := &Lit{T: vector(s.T.Kind, len(at))}
		for _, i := range at {
			l.V = append(l.V, s.V[i])
		}
		return l
	}
	return &Swizzle{x, at}
}

func (p *parser) primary() Expr {
	t := p.next()
	switch {
	case t.kind == tNumber:
		return &Lit{vector(t.num, 1), []uint32{t.val}}
	case t.text == "(":
		defer p.nest()()
		e := p.expression()
		p.want(")")
		return e
	case t.text == "true" || t.text == "false":
		return &Lit{boolType, []uint32{truth(t.text == "true")}}
	case t.text == "{":
		t.fail("a list in curly brackets isn't there: write float[](1.0, 2.0)")
	case t.kind != tName || reserved[t.text]:
		t.fail("%v doesn't belong here", t)
	}
	if ty := p.typeAt(t); ty != nil {
		p.at--
		ty = p.wantType()
		return p.construct(ty, t)
	}
	if p.is("(") {
		if _, isVar := p.lookup(t.text).(*Var); isVar {
			t.fail("%s is a variable, not a function", t.text)
		}
		return p.call(t)
	}
	v, _ := p.lookup(t.text).(*Var)
	if v == nil {
		if hint := missing[t.text]; hint != "" {
			t.fail("%s", hint)
		}
		t.fail("there is no %s", t.text)
	}
	return p.reference(v)
}

func (p *parser) reference(v *Var) Expr {
	if v.place == pInput && !slices.Contains(p.prog.Inputs, v) {
		p.prog.Inputs = append(p.prog.Inputs, v)
	}
	if c, ok := v.Init.(*Lit); ok && v.constant && v.Type.basic() {
		return c
	}
	return &Ref{v}
}

// arguments reads what stands in the brackets of a call.
func (p *parser) arguments() (args []Expr, at []token) {
	defer p.nest()()
	p.want("(")
	if p.take("void") {
		p.want(")")
		return
	}
	for !p.take(")") {
		if len(args) > 0 {
			p.want(",")
		}
		n := len(*p.block)
		at = append(at, p.peek())
		e := p.assignment()
		if e.Type() == voidType {
			at[len(at)-1].fail("this has no value")
		}
		p.keep(n, pointers(args)...)
		args = append(args, e)
	}
	return
}

func pointers(es []Expr) (ps []*Expr) {
	for i := range es {
		ps = append(ps, &es[i])
	}
	return
}

func (p *parser) construct(t *Type, at token) Expr {
	args, ats := p.arguments()
	if t == voidType || t.Kind == kSampler {
		at.fail("%v can't be used here", at)
	}
	if t.Elem != nil {
		if t.Len < 0 && len(args) > 0 {
			t = arrayOf(fitLength(t.Elem, args[0].Type()), len(args))
		}
		if unknownLength(t) || len(args) != t.Len {
			at.fail("%v needs %s, not %d", t, count(t.Len, "value"), len(args))
		}
		if t.size > maxVar {
			at.fail("this array is too large: %d numbers are the most", maxVar)
		}
		for i := range args {
			args[i] = p.coerce(args[i], t.Elem, ats[i])
		}
		return p.fold(&Build{t, args}, args...)
	}
	if t.Struct != nil {
		if len(args) != len(t.Struct.Fields) {
			at.fail("%v needs %s, not %d", t, count(len(t.Struct.Fields), "value"), len(args))
		}
		for i, f := range t.Struct.Fields {
			args[i] = p.coerce(args[i], f.Type, ats[i])
		}
		return p.fold(&Build{t, args}, args...)
	}
	if len(args) == 0 {
		at.fail("%v needs a value", t)
	}
	for i := range args {
		if !args[i].Type().basic() {
			ats[i].fail("a %v can't be made from a %v", t, args[i].Type())
		}
	}
	if len(args) == 1 {
		x := args[0]
		a := x.Type()
		if t.isMatrix() && (a.isScalar() || a.isMatrix()) {
			x = p.convert(x, kFloat)
			if a == t {
				return x
			}
			return p.fold(&Diagonal{t, x}, x)
		}
		if !t.isMatrix() && !a.isMatrix() {
			x = p.convert(x, t.Kind)
			if a.isScalar() {
				return swizzle(x, make([]uint8, t.Rows))
			}
			if a.Rows >= t.Rows {
				return swizzle(x, []uint8{0, 1, 2, 3}[:t.Rows])
			}
		}
	}
	n := 0
	for i := range args {
		a := args[i].Type()
		if n >= t.size {
			ats[i].fail("a %v has only %s", t, count(t.size, "number"))
		}
		if a.isMatrix() && (t.isMatrix() || t.Kind != kFloat) {
			ats[i].fail("a %v can't be made from a %v and other values", t, a)
		}
		args[i] = p.convert(args[i], t.Kind)
		if n += a.size; n > t.size {
			if a.isMatrix() || t.isMatrix() {
				ats[i].fail("a %v has only %s", t, count(t.size, "number"))
			}
			args[i] = swizzle(args[i], []uint8{0, 1, 2, 3}[:a.size-(n-t.size)])
		}
	}
	if n < t.size {
		at.fail("a %v needs %d numbers, and there are only %d", t, t.size, n)
	}
	return p.fold(&Build{t, args}, args...)
}

// call reads a call of a function whose name is t.
func (p *parser) call(t token) Expr {
	if t.text == "mainImage" {
		t.fail("mainImage can't be called")
	}
	args, ats := p.arguments()
	var f *Func
	for _, exact := range []bool{true, false} {
		for _, o := range p.funcs[t.text] {
			if f == nil && len(o.Params) == len(args) && fits(o, args, exact) {
				f = o
			}
		}
	}
	if f == nil {
		if e := p.builtin(t, args); e != nil {
			return e
		}
		if len(p.funcs[t.text]) > 0 {
			t.fail("there is no %s for (%s)", t.text, joinTypes(args))
		}
		if hint := unknownFuncs[t.text]; hint != "" {
			t.fail("%s", hint)
		}
		t.fail("there is no function %s", t.text)
	}
	return p.apply(f, args, ats)
}

var unknownFuncs = map[string]string{
	"texture2D": "texture2D is called texture here", "tex2D": "that is HLSL: write texture",
	"lerp": "that is HLSL: write mix", "frac": "that is HLSL: write fract", "saturate": "that is HLSL: write clamp(x, 0.0, 1.0)",
	"mul": "that is HLSL: write a * b", "atan2": "that is HLSL: write atan(y, x)", "fmod": "that is HLSL: write mod", "rsqrt": "that is HLSL: write inversesqrt",
	"ddx": "that is HLSL: write dFdx", "ddy": "that is HLSL: write dFdy",
}

func fits(f *Func, args []Expr, exact bool) bool {
	for i, a := range args {
		v := f.Params[i]
		if !same(a.Type(), v.Type) && (exact || v.out || !converts(a.Type(), v.Type)) {
			return false
		}
	}
	return true
}

// apply calls a function of the text.
func (p *parser) apply(f *Func, args []Expr, ats []token) Expr {
	if p.fn == nil {
		if len(ats) > 0 {
			ats[0].fail("%s can't be called here", f.Name)
		}
		p.peek().fail("%s can't be called here", f.Name)
	}
	if !slices.Contains(p.fn.calls, f) {
		p.fn.calls = append(p.fn.calls, f)
	}
	for i, v := range f.Params {
		if !v.out {
			args[i] = p.coerce(args[i], v.Type, ats[i])
		}
	}
	if !f.effects {
		return &Apply{f, args}
	}
	if f.globals {
		p.fn.effects, p.fn.globals = true, true
	}
	// What is given back goes through variables of our own.
	var after []Stmt
	args = slices.Clone(args)
	for i, v := range f.Params {
		if !v.out {
			continue
		}
		p.changes(args[i], ats[i])
		d := &Declare{Var: p.newVar("", v.Type, pLocal)}
		d.Var.written = true
		if v.in {
			d.Init = args[i]
		}
		p.emit(d)
		after = append(after, &Assign{args[i], &Ref{d.Var}})
		args[i] = &Ref{d.Var}
	}
	s := &Perform{F: f, Args: args}
	var result Expr = zero(voidType)
	if f.Result != voidType {
		s.Dst = p.newVar("", f.Result, pLocal)
		p.emit(&Declare{Var: s.Dst})
		result = &Ref{s.Dst}
	}
	p.emit(s)
	*p.block = append(*p.block, after...)
	return result
}

// finish checks what only the whole text shows.
func (p *parser) finish() {
	if p.prog.Main == nil {
		pos{1, 1}.fail("there is no function: void mainImage(out vec4 color, in vec2 pos)")
	}
	var order []*Func
	var visit func(f *Func)
	visit = func(f *Func) {
		switch f.mark {
		case 1:
			f.at.fail("%s calls itself, maybe through others", f.Name)
		case 2:
			return
		}
		f.mark = 1
		if !f.defined {
			f.at.fail("%s is only announced, and what it does is missing", f.Name)
		}
		for _, c := range f.calls {
			visit(c)
		}
		f.mark = 2
		order = append(order, f)
	}
	visit(p.prog.Main) // the others aren't used
	for _, f := range p.prog.Funcs {
		visit(f)
	}
	p.prog.Funcs = order[:slices.Index(order, p.prog.Main)+1]
	for i, f := range p.prog.Funcs {
		f.ID = i
	}
}
