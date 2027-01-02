package shade

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// HLSL and Metal are so close that one writer does both. What a statement or
// an operator does is the same; the functions and the declarations around them
// differ. Nothing from the effect's own text gets into the result: names are
// made of numbers.

// HLSL returns the effect as text for Direct3D's compiler, for shader model 5.
// The function main is the pixel shader. The block is constant buffer 0.
func (p *Program) HLSL() (string, error) { return p.text(false) }

// Metal returns the effect as text for Metal's compiler, which has to be told
// to leave out fast maths, so that what is no number is found. The fragment
// function is effect. The block is buffer 0.
func (p *Program) Metal() (string, error) { return p.text(true) }

// maxUnrolled is how many turns of loops Direct3D's compiler has to write out.
const maxUnrolled = 512

type text struct {
	metal   bool
	b       *strings.Builder // where statements go
	head    strings.Builder  // types, constants and helpers
	rows    map[*Var]int
	made    map[string]bool // what head has
	consts  map[*Lit]string
	temps   int
	depth   int
	derives derives
	next    [][]Stmt // of the loops around
	turns   int      // of those that are written out
	rations bool     // loops are counted, in left
	counted []*Loop  // around, with their Until
}

func (p *Program) text(metal bool) (s string, err error) {
	if err := p.checkSamplers(); err != nil {
		return "", err
	}
	defer func() {
		switch e := recover().(type) {
		case nil:
		case *Error:
			s, err = "", e
		default:
			panic(e)
		}
	}()
	w := &text{metal: metal, rations: p.work.Counted, made: map[string]bool{}, consts: map[*Lit]string{}, derives: derives{}}
	var n int
	w.rows, n = p.rows()
	var body strings.Builder
	w.b = &body

	var with, take, give []string // for Metal: the effect's parts
	if metal {
		w.line("struct Effect {\nconstant uint4 *u;\nfloat4 place;")
		with, take, give = []string{"u(u_)"}, []string{"constant uint4 *u_"}, []string{"u"}
	}
	params := []string{"float4 place [[position]]", "constant uint4 *u [[buffer(0)]]"}
	slot := 0
	for _, v := range p.Inputs {
		if v.Type.Kind != kSampler {
			continue
		}
		if metal {
			t, s := fmt.Sprint("t", v.ID), fmt.Sprint("s", v.ID)
			w.line("texture2d<float> %s;\nsampler %s;", t, s)
			with = append(with, t+"("+t+"_)", s+"("+s+"_)")
			take = append(take, "texture2d<float> "+t+"_", "sampler "+s+"_")
			give = append(give, t, s)
			params = append(params, fmt.Sprintf("texture2d<float> %s [[texture(%d)]]", t, slot), fmt.Sprintf("sampler %s [[sampler(%d)]]", s, slot))
		} else {
			w.line("Texture2D<float4> t%d : register(t%d);\nSamplerState s%d : register(s%d);", v.ID, slot, v.ID, slot)
		}
		slot++
	}
	for _, v := range p.Globals {
		if fixedValue(v) == nil {
			static := "static "
			if metal {
				static = ""
			}
			w.line("%s%s v%d;", static, w.typ(v.Type), v.ID)
		}
	}
	if w.rations && metal {
		w.line("int left;")
	} else if w.rations {
		w.line("static int left;")
	}
	if metal {
		w.line("Effect(%s) : %s {}", strings.Join(take, ", "), strings.Join(with, ", "))
	}
	for _, f := range p.Funcs {
		w.derives[f] = w.derives.block(f.Body)
		w.function(f)
	}
	w.line("float4 run(float4 at) {")
	w.line("place = float4(at.x, %s - at.y, 0.0, 1.0);", w.bitsAs("float", "u[0].y"))
	if w.rations {
		w.line("left = %s;", w.bitsAs("int", "u[0].z"))
	}
	for _, v := range p.Globals {
		if fixedValue(v) == nil {
			w.line("v%d = %s;", v.ID, w.value(v.Init, v.Type))
		}
	}
	w.line("float4 c = float4(0.0, 0.0, 0.0, 0.0);\nf%d(c, place.xy);", p.Main.ID)
	if w.rations {
		kill := "discard"
		if metal {
			kill = "discard_fragment()"
		}
		w.line("if (left <= 0) %s;", kill)
	}
	w.helper("isnan", vector(kFloat, 4))
	w.line("c = %s;", w.choose("isnan_float4(c)", "float4(0.0, 0.0, 0.0, 0.0)", "c", true))
	w.line("return %s(%[2]d.0, %s(-%[2]d.0, c));\n}", w.fn("min"), halfMost, w.fn("max"))
	if metal {
		w.line("};\nfragment float4 effect(%s) {\nEffect e(%s);\nreturn e.run(place);\n}", strings.Join(params, ", "), strings.Join(give, ", "))
	} else {
		w.line("float4 main(float4 at : SV_Position) : SV_Target { return run(at); }")
	}

	var all strings.Builder
	if metal {
		all.WriteString("#include <metal_stdlib>\nusing namespace metal;\n")
	} else {
		fmt.Fprintf(&all, "cbuffer Block : register(b0) { uint4 u[%d]; };\nstatic float4 place;\n", n)
	}
	all.WriteString(w.head.String())
	all.WriteString(body.String())
	return all.String(), nil
}

func (w *text) line(format string, a ...any) {
	fmt.Fprintf(w.b, format, a...)
	w.b.WriteByte('\n')
	if w.b.Len() > maxOutput {
		tooMuch("it becomes too long for a graphics card")
	}
}

// fn returns the name of a function that Metal calls something else.
func (w *text) fn(name string) string {
	if w.metal {
		switch name {
		case "min", "max":
			return "f" + name // the other number, if one is none
		case "round":
			return "rint"
		case "ddx":
			return "dfdx"
		case "ddy":
			return "dfdy"
		}
	}
	return name
}

// bitsAs reads bits as another type.
func (w *text) bitsAs(t, x string) string {
	if w.metal {
		return "as_type<" + t + ">(" + x + ")"
	}
	return "as" + strings.TrimRight(t, "234") + "(" + x + ")"
}

// typ returns the name of a type, and declares it if it is made up of others.
// In Metal an array is in a struct, since it can't be returned or get a value
// as a whole otherwise. In HLSL it isn't: its compiler can only change elements
// at run time in an array that stands for itself.
func (w *text) typ(t *Type) string {
	switch {
	case t.Elem != nil:
		e := w.typ(t.Elem)
		name := fmt.Sprintf("A%d_%s", t.Len, e)
		if !w.made[name] {
			w.made[name] = true
			how := "typedef %s %s[%d];\n"
			if w.metal {
				how = "struct %[2]s { %[1]s e[%[3]d]; };\n"
			}
			fmt.Fprintf(&w.head, how, e, name, t.Len)
		}
		return name
	case t.Struct != nil:
		name := fmt.Sprint("S", t.Struct.ID)
		if !w.made[name] {
			w.made[name] = true
			var b strings.Builder
			for i, f := range t.Struct.Fields {
				fmt.Fprintf(&b, " %s m%d;", w.typ(f.Type), i)
			}
			fmt.Fprintf(&w.head, "struct %s {%s };\n", name, b.String())
		}
		return name
	case t == voidType:
		return "void"
	case t.Cols > 1:
		return fmt.Sprintf("float%dx%d", t.Cols, t.Rows)
	}
	name := [...]string{kBool: "bool", kInt: "int", kUint: "uint", kFloat: "float"}[t.Kind]
	if t.Rows > 1 {
		name += strconv.Itoa(t.Rows)
	}
	return name
}

// e is what leads from a value to what has a number in it.
func (w *text) e(t *Type) string {
	if w.metal && t.Elem != nil {
		return ".e"
	}
	return ""
}

func digits(k scalar, b uint32) string {
	switch k {
	case kBool:
		return strconv.FormatBool(b != 0)
	case kInt:
		if b == 1<<31 {
			return "int(0x80000000u)"
		}
		return "(" + strconv.Itoa(int(int32(b))) + ")"
	case kUint:
		return strconv.FormatUint(uint64(b), 10) + "u"
	}
	s := strconv.FormatFloat(float64(math.Float32frombits(b)), 'e', -1, 32)
	return "(" + s + "f)"
}

func (w *text) zero(t *Type) string {
	if w.metal {
		return w.typ(t) + "{}"
	}
	return "((" + w.typ(t) + ")0)"
}

func (w *text) lit(l *Lit) string {
	t := l.T
	if t.isScalar() {
		if t.Kind == kFloat && !finite(l.V[0]) {
			return w.bitsAs("float", digits(kUint, l.V[0]))
		}
		return digits(t.Kind, l.V[0])
	}
	if isZero(l.V) {
		return w.zero(t)
	}
	if t.basic() {
		return w.typ(t) + "(" + strings.Join(w.numbers(t, l.V), ", ") + ")"
	}
	name := w.consts[l]
	if name == "" {
		name = fmt.Sprint("k", len(w.consts))
		w.consts[l] = name
		how := "static const"
		if w.metal {
			how = "constant"
		}
		ty := w.typ(t)
		fmt.Fprintf(&w.head, "%s %s %s = %s;\n", how, ty, name, w.braces(t, l.V))
	}
	return name
}

func (w *text) numbers(t *Type, v []uint32) (s []string) {
	for _, b := range v {
		s = append(s, w.lit(&Lit{vector(t.Kind, 1), []uint32{b}}))
	}
	return s
}

func (w *text) braces(t *Type, v []uint32) string {
	var parts []string
	switch {
	case t.Elem != nil:
		for i := range t.Len {
			parts = append(parts, w.braces(t.Elem, v[i*t.Elem.size:][:t.Elem.size]))
		}
		s := "{ " + strings.Join(parts, ", ") + " }"
		if w.metal {
			s = "{ " + s + " }"
		}
		return s
	case t.Struct != nil:
		for _, f := range t.Struct.Fields {
			parts = append(parts, w.braces(f.Type, v[f.at:][:f.Type.size]))
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case t.isScalar():
		return w.numbers(t, v)[0]
	}
	return w.typ(t) + "(" + strings.Join(w.numbers(t, v), ", ") + ")"
}

func (w *text) function(f *Func) {
	var ps []string
	for _, v := range f.Params {
		if v.Type.Kind == kSampler {
			if w.metal {
				ps = append(ps, fmt.Sprintf("texture2d<float> t%d, sampler s%d", v.ID, v.ID))
			} else {
				ps = append(ps, fmt.Sprintf("Texture2D<float4> t%d, SamplerState s%d", v.ID, v.ID))
			}
			continue
		}
		before, amp := "", ""
		if v.out && w.metal {
			before, amp = "thread ", "&"
		} else if v.out {
			before = "inout "
		}
		ps = append(ps, fmt.Sprintf("%s%s %sv%d", before, w.typ(v.Type), amp, v.ID))
	}
	w.line("%s f%d(%s) {", w.typ(f.Result), f.ID, strings.Join(ps, ", "))
	w.block(f.Body)
	if n := len(f.Body); f.Result != voidType {
		if n == 0 || !isReturn(f.Body[n-1]) {
			w.line("return %s;", w.zero(f.Result))
		}
	}
	w.line("}")
}

func isReturn(s Stmt) bool { _, ok := s.(*Return); return ok }

func (w *text) block(b []Stmt) {
	for _, s := range b {
		w.stmt(s)
	}
}

// value returns e, or the zero of a type.
func (w *text) value(e Expr, t *Type) string {
	if e == nil {
		return w.zero(t)
	}
	return w.expr(e)
}

func (w *text) stmt(s Stmt) {
	w.depth = 0
	switch s := s.(type) {
	case *Declare:
		x := w.value(s.Init, s.Var.Type)
		w.line("%s v%d = %s;", w.typ(s.Var.Type), s.Var.ID, x)
	case *Assign:
		w.assign(s.To, w.expr(s.X))
	case *If:
		w.line("if (%s) {", w.expr(s.Cond))
		w.block(s.Then)
		if len(s.Else) > 0 {
			w.line("} else {")
			w.block(s.Else)
		}
		w.line("}")
	case *Loop:
		w.loop(s)
	case *Break:
		w.line("break;")
	case *Continue:
		next := w.next[len(w.next)-1]
		w.line("{")
		w.block(next)
		w.line("continue;\n}")
	case *Return:
		x := ""
		if s.X != nil {
			if x = " " + w.expr(s.X); len(w.counted) > 0 {
				x = " " + w.temp(s.X.Type(), x)
			}
		}
		for _, l := range w.counted {
			w.takeOff(l)
		}
		w.line("return%s;", x)
	case *Perform:
		x := w.apply(s.F, s.Args)
		if s.Dst != nil {
			x = fmt.Sprintf("v%d = %s", s.Dst.ID, x)
		}
		w.line("%s;", x)
	}
}

func (w *text) loop(s *Loop) {
	turns := w.turns
	defer func() { w.turns = turns }()
	cond := s.Cond
	until := s.Until
	if s.Ration == 0 {
		until = nil
	}
	if until != nil {
		cond = until.cond
		w.line("int %s = %d + %d * (left > 0 ? min(left / %d + 1, %d) : 0);", w.name(until.end), until.first, until.by, s.Ration, s.Max)
		w.block(until.lower)
	}
	if !w.metal {
		if w.derives.block(s.Head) || w.derives.expr(s.Cond) || w.derives.block(s.Body) || w.derives.block(s.Next) {
			// Where neighbours are compared, all have to be in the same turn.
			// Direct3D's compiler sees to that by writing the loop out.
			if w.turns = max(w.turns, 1) * max(s.Max, 1); w.turns > maxUnrolled {
				tooMuch("a loop with dFdx, dFdy or fwidth inside runs too often for Direct3D")
			}
			w.line("[unroll(%d)]", max(s.Max, 1))
		} else {
			w.line("[loop]") // or it would write this out as well, and take long
		}
	}
	if floatCounter(s) {
		w.temps++
		w.line("for (int n%d = 0; n%[1]d <= %d; n%[1]d++) {", w.temps, s.Max)
	} else {
		w.line("while (true) {")
	}
	w.block(s.Head)
	w.depth = 0
	w.line("if (!%s) break;", w.expr(cond))
	if until != nil {
		w.counted = append(w.counted, s)
	} else if s.Ration > 0 {
		w.line("if (left <= 0) break;\nleft -= %d;", s.Ration)
	}
	w.next = append(w.next, s.Next)
	body := s.Body
	if until != nil {
		body = until.body
	}
	w.block(body)
	w.next = w.next[:len(w.next)-1]
	w.block(s.Next)
	w.line("}")
	if until != nil {
		w.counted = w.counted[:len(w.counted)-1]
		w.takeOff(s)
	}
}

// takeOff takes the turns of a loop off the ration, with the one that it is in.
func (w *text) takeOff(l *Loop) {
	u := l.Until
	w.line("left -= ((%s - (%d)) / %d + 1) * %d;", w.name(u.of), u.first, u.by, l.Ration)
}

// temp puts a value in a variable of its own.
func (w *text) temp(t *Type, x string) string {
	w.temps++
	n := fmt.Sprint("x", w.temps)
	w.line("%s %s = %s;", w.typ(t), n, x)
	return n
}

// once returns something that can stand in several places.
func (w *text) once(e Expr) string {
	x := w.expr(e)
	if _, ok := e.(*Ref); ok {
		return x
	}
	return w.temp(e.Type(), x)
}

// fixed reports whether HLSL can assign to e: it can't to a part of a vector or
// matrix that is only known when the effect runs, or of an array in a struct.
func (w *text) fixed(e Expr) bool {
	for {
		switch x := e.(type) {
		case *Member:
			e = x.X
		case *Swizzle:
			e = x.X
		case *Index:
			if _, ok := element(x); !ok && !w.metal && (x.X.Type().basic() || inStruct(x.X)) {
				return false
			}
			e = x.X
		default:
			return true
		}
	}
}

func inStruct(e Expr) bool {
	for {
		switch x := e.(type) {
		case *Member:
			return true
		case *Index:
			e = x.X
		default:
			return false
		}
	}
}

func (w *text) assign(to Expr, x string) {
	if s, ok := to.(*Swizzle); ok {
		if in, ok := s.X.(*Swizzle); ok {
			at := make([]uint8, len(s.At))
			for i, a := range s.At {
				at[i] = in.At[a]
			}
			w.assign(&Swizzle{in.X, at}, x)
			return
		}
		if s.X.Type().Rows == 1 {
			w.assign(s.X, x)
			return
		}
	}
	if w.fixed(to) {
		if i, ok := to.(*Index); ok {
			if s, ok := i.X.(*Swizzle); ok {
				w.through(s, i, x)
				return
			}
		}
		w.line("%s = %s;", w.expr(to), x)
		return
	}
	switch e := to.(type) {
	case *Index:
		t := e.X.Type()
		if _, ok := element(e); !ok && t.basic() && w.fixed(e.X) && root(e.X) != nil {
			if _, ok := e.X.(*Swizzle); !ok {
				w.helper("set", t)
				x = w.temp(e.Type(), x)
				w.line("set_%s(%s, %s, %s);", w.typ(t), w.expr(e.X), w.expr(e.I), x)
				return
			}
		}
		w.through(e.X, e, x)
	case *Swizzle:
		w.through(e.X, e, x)
	case *Member:
		w.through(e.X, e, x)
	}
}

// through changes a part of whole by way of a copy.
func (w *text) through(whole, part Expr, x string) {
	x = w.temp(part.Type(), x)
	v := &Var{ID: -1, Type: whole.Type()}
	w.temps++
	v.ID = -w.temps
	w.line("%s %s = %s;", w.typ(v.Type), w.name(v), w.expr(whole))
	r := &Ref{v}
	switch e := part.(type) {
	case *Index:
		w.assign(&Index{r, e.I}, x)
	case *Swizzle:
		w.assign(&Swizzle{r, e.At}, x)
	case *Member:
		w.assign(&Member{r, e.N}, x)
	}
	w.assign(whole, w.name(v))
}

func (w *text) name(v *Var) string {
	if v.ID < 0 {
		return fmt.Sprint("y", -v.ID)
	}
	return fmt.Sprint("v", v.ID)
}

// expr returns an expression that can stand next to any operator.
func (w *text) expr(e Expr) string {
	around := w.depth
	w.depth = 0
	s := w.plain(e)
	d := w.depth + 1
	if d > 20 {
		// Compilers only follow so many brackets.
		s, d = w.temp(e.Type(), s), 1
	}
	w.depth = max(around, d)
	return s
}

const xyzw = "xyzw"

func (w *text) plain(e Expr) string {
	switch e := e.(type) {
	case *Lit:
		return w.lit(e)
	case *Ref:
		return w.ref(e.Var)
	case *Member:
		return fmt.Sprintf("%s.m%d", w.expr(e.X), e.N)
	case *Index:
		x := w.expr(e.X)
		i, last := "", e.X.Type().size/e.Type().size-1
		if n, ok := element(e); ok {
			i = strconv.Itoa(n)
		} else {
			i = fmt.Sprintf("clamp(%s, 0, %d)", w.expr(e.I), last)
		}
		return x + w.e(e.X.Type()) + "[" + i + "]"
	case *Swizzle:
		x := w.expr(e.X)
		if e.X.Type().Rows == 1 {
			if len(e.At) == 1 {
				return x
			}
			if w.metal {
				return w.typ(e.Type()) + "(" + x + ")"
			}
			return "((" + w.typ(e.Type()) + ")" + x + ")"
		}
		at := make([]byte, len(e.At))
		for i, a := range e.At {
			at[i] = xyzw[a]
		}
		return x + "." + string(at)
	case *Unary:
		x := w.expr(e.X)
		t := e.X.Type()
		switch {
		case e.Op == oNeg && t.isInt():
			return w.wrap(t, "0u - "+w.asUint(t, x))
		case e.Op == oNeg && t.isMatrix() && w.metal:
			return "(" + x + " * -1.0)"
		case e.Op == oNeg:
			return "(-" + x + ")"
		case t.Kind == kBool:
			return "(!" + x + ")"
		}
		return "(~" + x + ")"
	case *Binary:
		return w.binary(e)
	case *Mul:
		x, y := w.expr(e.X), w.expr(e.Y)
		if w.metal {
			return "(" + x + " * " + y + ")"
		}
		// What are rows there are columns here, so all is the other way.
		return "mul(" + y + ", " + x + ")"
	case *Equal:
		t := e.X.Type()
		w.helper("same", t)
		s := fmt.Sprintf("same_%s(%s, %s)", w.typ(t), w.expr(e.X), w.expr(e.Y))
		if e.Not {
			return "(!" + s + ")"
		}
		return s
	case *Convert:
		return w.convert(e.X.Type(), e.T, w.expr(e.X))
	case *Build:
		return w.build(e)
	case *Diagonal:
		x := w.once(e.X)
		n, from := e.T.Rows, e.X.Type().Rows
		var parts []string
		for c := range n {
			for r := range n {
				switch {
				case from == 1 && c == r:
					parts = append(parts, x)
				case from > 1 && c < from && r < from:
					parts = append(parts, fmt.Sprintf("%s[%d][%d]", x, c, r))
				case from > 1 && c == r:
					parts = append(parts, "1.0")
				default:
					parts = append(parts, "0.0")
				}
			}
		}
		return w.typ(e.T) + "(" + strings.Join(parts, ", ") + ")"
	case *Call:
		return w.call(e)
	case *Apply:
		return w.apply(e.F, e.Args)
	case *Choose:
		c, x, y := w.expr(e.If), w.expr(e.X), w.expr(e.Y)
		if t := e.Type(); !t.basic() || t.isMatrix() {
			w.helper("pick", t)
			return fmt.Sprintf("pick_%s(%s, %s, %s)", w.typ(t), c, x, y)
		}
		return w.choose(c, x, y, false)
	}
	panic("shade: an unknown expression")
}

// choose is c ? x : y. With each, c is a vector, and says it for each part.
func (w *text) choose(c, x, y string, each bool) string {
	if each && w.metal {
		return "select(" + y + ", " + x + ", " + c + ")"
	}
	return "(" + c + " ? " + x + " : " + y + ")"
}

func (w *text) ref(v *Var) string {
	if l := fixedValue(v); l != nil {
		return w.lit(l)
	}
	if v.place != pInput {
		return w.name(v)
	}
	if v.Name == "gl_FragCoord" {
		return "place"
	}
	var cols []string
	for c := range v.Type.Cols {
		x := fmt.Sprintf("u[%d].%s", w.rows[v]+c, xyzw[:v.Type.Rows])
		switch v.Type.Kind {
		case kBool:
			x = "(" + x + " != 0u)"
		case kInt, kFloat:
			x = w.bitsAs(w.typ(vector(v.Type.Kind, v.Type.Rows)), x)
		}
		cols = append(cols, x)
	}
	if len(cols) == 1 {
		return cols[0]
	}
	return w.typ(v.Type) + "(" + strings.Join(cols, ", ") + ")"
}

func (w *text) apply(f *Func, args []Expr) string {
	var as []string
	for i, a := range args {
		if f.Params[i].Type.Kind == kSampler {
			id := a.(*Ref).Var.ID
			as = append(as, fmt.Sprintf("t%d, s%d", id, id))
			continue
		}
		as = append(as, w.expr(a))
	}
	return fmt.Sprintf("f%d(%s)", f.ID, strings.Join(as, ", "))
}

func (w *text) build(e *Build) string {
	t := e.T
	if !t.basic() {
		w.temps++
		n := fmt.Sprint("x", w.temps)
		var xs []string
		for _, a := range e.Args {
			xs = append(xs, w.expr(a))
		}
		w.line("%s %s;", w.typ(t), n)
		for i, x := range xs {
			if t.Elem != nil {
				w.line("%s%s[%d] = %s;", n, w.e(t), i, x)
			} else {
				w.line("%s.m%d = %s;", n, i, x)
			}
		}
		return n
	}
	columns := true // each argument is a column
	for _, a := range e.Args {
		columns = columns && !a.Type().isMatrix() && a.Type().Rows == t.Rows
	}
	var parts []string
	for _, a := range e.Args {
		at := a.Type()
		switch {
		case at.isMatrix():
			x := w.once(a)
			for c := range at.Cols {
				for r := range at.Rows {
					parts = append(parts, fmt.Sprintf("%s[%d][%d]", x, c, r))
				}
			}
		case t.isMatrix() && !columns && at.Rows > 1:
			x := w.once(a)
			for r := range at.Rows {
				parts = append(parts, x+"."+xyzw[r:r+1])
			}
		default:
			parts = append(parts, w.expr(a))
		}
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return w.typ(t) + "(" + strings.Join(parts, ", ") + ")"
}

func (w *text) asUint(t *Type, x string) string {
	if t.Kind == kUint {
		return x
	}
	return w.typ(vector(kUint, t.Rows)) + "(" + x + ")"
}

// wrap turns the sum of whole numbers back into its type. It is worked out
// without a sign, since what is too large for one with a sign is nobody's
// business in Metal.
func (w *text) wrap(t *Type, x string) string {
	if t.Kind == kUint {
		return "(" + x + ")"
	}
	return w.typ(t) + "(" + x + ")"
}

func (w *text) binary(e *Binary) string {
	xt, yt := e.X.Type(), e.Y.Type()
	x, y := w.expr(e.X), w.expr(e.Y)
	if w.metal && (xt.isMatrix() || yt.isMatrix()) {
		t := xt
		if yt.isMatrix() {
			t = yt
		}
		name := map[opcode]string{oAdd: "add", oSub: "sub", oMul: "times", oDiv: "over"}[e.Op]
		sign := map[opcode]string{oAdd: "+", oSub: "-", oMul: "*", oDiv: "/"}[e.Op]
		name = fmt.Sprintf("%s_%s_%s", name, w.typ(xt), w.typ(yt))
		if !w.made[name] {
			w.made[name] = true
			part := func(t *Type, n string, i int) string {
				if t.isMatrix() {
					return fmt.Sprintf("%s[%d]", n, i)
				}
				return n
			}
			var cols []string
			for i := range t.Cols {
				cols = append(cols, part(xt, "x", i)+" "+sign+" "+part(yt, "y", i))
			}
			fmt.Fprintf(&w.head, "%s %s(%s x, %s y) { return %[1]s(%[5]s); }\n", w.typ(t), name, w.typ(xt), w.typ(yt), strings.Join(cols, ", "))
		}
		return name + "(" + x + ", " + y + ")"
	}
	// Whole numbers need both sides alike for the helpers.
	t := xt
	if yt.Rows > xt.Rows {
		t = yt
	}
	alike := func() {
		for _, s := range []struct {
			t *Type
			x *string
		}{{xt, &x}, {yt, &y}} {
			if s.t.Rows < t.Rows {
				if w.metal {
					*s.x = w.typ(vector(s.t.Kind, t.Rows)) + "(" + *s.x + ")"
				} else {
					*s.x = "((" + w.typ(vector(s.t.Kind, t.Rows)) + ")" + *s.x + ")"
				}
			}
		}
	}
	helper := func(name string) string {
		alike()
		w.helper(name, t)
		return name + "_" + w.typ(t) + "(" + x + ", " + y + ")"
	}
	op := map[opcode]string{oAdd: "+", oSub: "-", oMul: "*", oDiv: "/", oAnd: "&", oOr: "|", oXor: "^",
		oShl: "<<", oShr: ">>", oLess: "<", oLessEq: "<=", oEq: "==", oNotEq: "!="}[e.Op]
	switch e.Op {
	case oAdd, oSub, oMul:
		if t.isInt() {
			return w.wrap(t, w.asUint(xt, x)+" "+op+" "+w.asUint(yt, y))
		}
	case oDiv, oMod:
		if t.isInt() || e.Op == oMod {
			return helper(map[opcode]string{oDiv: "div", oMod: "mod"}[e.Op])
		}
	case oShl:
		alike()
		return w.wrap(t, w.asUint(t, x)+" << ("+w.asUint(vector(yt.Kind, t.Rows), y)+" & 31u)")
	case oShr:
		alike()
		return "(" + x + " >> (" + y + " & 31))"
	case oAnd, oOr, oXor:
		if t.Kind == kBool {
			op = map[opcode]string{oAnd: "&&", oOr: "||", oXor: "!="}[e.Op]
		}
	case oMin, oMax:
		alike()
		f := map[opcode]string{oMin: "min", oMax: "max"}[e.Op]
		if t.isFloat() {
			f = w.fn(f)
		}
		return f + "(" + x + ", " + y + ")"
	}
	return "(" + x + " " + op + " " + y + ")"
}

func (w *text) convert(from, to *Type, x string) string {
	switch {
	case from.Kind == to.Kind:
		return x
	case to.Kind == kBool:
		return "(" + x + " != " + map[scalar]string{kFloat: "0.0", kInt: "0", kUint: "0u"}[from.Kind] + ")"
	case from.Kind == kFloat:
		name := "toint"
		if to.Kind == kUint {
			name = "touint"
		}
		w.helper(name, from)
		return name + "_" + w.typ(from) + "(" + x + ")"
	}
	return w.typ(to) + "(" + x + ")"
}

func (w *text) call(e *Call) string {
	switch e.Op {
	case oTexture, oFetch, oTexSize:
		id := e.Args[0].(*Ref).Var.ID
		args := []string{fmt.Sprint("t", id)}
		name := map[opcode]string{oTexture: "look", oFetch: "fetch", oTexSize: "size"}[e.Op]
		if e.Op == oTexture {
			args = append(args, fmt.Sprint("s", id))
		}
		if e.Op != oTexSize {
			args = append(args, w.expr(e.Args[1]))
		}
		w.helper(name, nil)
		return name + "(" + strings.Join(args, ", ") + ")"
	}
	t := e.Args[0].Type()
	var args []string
	for _, a := range e.Args {
		args = append(args, w.expr(a))
	}
	all := strings.Join(args, ", ")
	helper := func(name string) string {
		w.helper(name, t)
		return name + "_" + w.typ(t) + "(" + all + ")"
	}
	native := func(name string) string { return w.fn(name) + "(" + all + ")" }
	if t.isInt() {
		switch e.Op {
		case oAbs:
			return helper("abs")
		case oSign:
			return helper("sign")
		case oMin:
			return "min(" + all + ")"
		case oMax:
			return "max(" + all + ")"
		case oClamp:
			return "min(max(" + args[0] + ", " + args[1] + "), " + args[2] + ")"
		}
	}
	switch e.Op {
	case oSame:
		return w.bitsAs(w.typ(e.T), all)
	case oClamp:
		return fmt.Sprintf("%s(%s(%s, %s), %s)", w.fn("min"), w.fn("max"), args[0], args[1], args[2])
	case oStep:
		return w.typ(t) + "(!(" + args[1] + " < " + args[0] + "))"
	case oDy:
		return "(-" + native("ddy") + ")" // y goes down on the card
	case oLength:
		if t.Rows == 1 {
			return native("abs")
		}
	case oNormalize:
		if t.Rows == 1 {
			return helper("sign")
		}
	}
	if name := map[opcode]string{oMod: "mod", oSign: "sign", oFract: "fraction", oPow: "power", oMix: "mix", oSmooth: "smooth",
		oIsNaN: "isnan", oIsInf: "isinf", oAtan2: "atan", oNormalize: "unit"}[e.Op]; name != "" {
		return helper(name)
	}
	return native(map[opcode]string{oMin: "min", oMax: "max", oAbs: "abs", oFloor: "floor", oCeil: "ceil", oTrunc: "trunc",
		oRound: "round", oSqrt: "sqrt", oInvSqrt: "rsqrt", oSin: "sin", oCos: "cos", oTan: "tan", oAsin: "asin", oAcos: "acos",
		oAtan: "atan", oExp: "exp", oExp2: "exp2", oLog: "log", oLog2: "log2", oDx: "ddx", oDot: "dot", oLength: "length",
		oCross: "cross", oAny: "any", oAll: "all", oTranspose: "transpose"}[e.Op])
}

// helpers are functions that both languages lack, or have with gaps. T is the
// type, I, U and B the same with other numbers. PICK(c, x, y) chooses for each
// part.
var helpers = map[string]string{
	"mod":      `T mod_T(T x, T y) { return x - y * floor(x / y); }`,
	"fraction": `T fraction_T(T x) { return x - floor(x); }`,
	"mix":      `T mix_T(T x, T y, T a) { return x * (1.0 - a) + y * a; }`,
	"unit":     `T unit_T(T x) { return x * rsqrt(dot(x, x)); }`,
	"sign":     `T sign_T(T x) { return T(x > ZERO) - T(x < ZERO); }`,
	"isnan":    `B isnan_T(T x) { return (BITS(x) & 0x7fffffffu) > 0x7f800000u; }`,
	"isinf":    `B isinf_T(T x) { return (BITS(x) & 0x7fffffffu) == 0x7f800000u; }`,
	"smooth": `T smooth_T(T a, T b, T x) {
T t = FMIN(FMAX((x - a) / (b - a), ZERO), T(ONES));
return t * t * (3.0 - 2.0 * t); }`,
	"atan": `T atan_T(T y, T x) { return PICK((x == ZERO) && (y == ZERO), ZERO, atan2(y, x)); }`,
	// What is below zero has no power, as on most cards.
	"power": `T power_T(T x, T y) {
T r = PICK(x == ZERO, PICK(y > ZERO, ZERO, T(INFS)), exp2(y * log2(x)));
return PICK(y == ZERO, T(ONES), r); }`,
	"toint": `I toint_T(T x) {
I r = PICK(x >= 2147483648.0, I(MOSTS), PICK(x < -2147483648.0, I(LEASTS), I(x)));
return PICK((BITS(x) & 0x7fffffffu) > 0x7f800000u, I(NONES), r); }`,
	"touint": `U touint_T(T x) {
return PICK(x > ZERO, PICK(x >= 4294967296.0, U(UMOSTS), U(x)), U(UNONES)); }`,
	"abs": `T abs_T(T x) { return max(x, T(0u - U(x))); }`,
}

var wholeHelpers = map[string]string{
	"sign": `T sign_T(T x) { return min(max(x, -1), 1); }`,
	"div": `T div_T(T x, T y) {
T q = x / PICK((y == 0) || (y == -1), T(IONES), y);
return PICK(y == 0, T(NONES), PICK(y == -1, T(0u - U(x)), q)); }`,
	"mod": `T mod_T(T x, T y) { return PICK((y == 0) || (y == -1), T(NONES), x % PICK((y == 0) || (y == -1), T(IONES), y)); }`,
}

var uintHelpers = map[string]string{
	"div": `T div_T(T x, T y) { return PICK(y == 0u, T(UNONES), x / PICK(y == 0u, T(UONES), y)); }`,
	"mod": `T mod_T(T x, T y) { return PICK(y == 0u, T(UNONES), x % PICK(y == 0u, T(UONES), y)); }`,
}

var hlslTextures = map[string]string{
	"look": `float4 look(Texture2D<float4> t, SamplerState s, float2 p) { return t.SampleLevel(s, float2(p.x, 1.0 - p.y), 0.0); }`,
	"size": `int2 size(Texture2D<float4> t) { uint w, h; t.GetDimensions(w, h); return int2(w, h); }`,
	"fetch": `float4 fetch(Texture2D<float4> t, int2 p) {
int2 n = size(t);
p = clamp(p, int2(0, 0), n - 1);
return t.Load(int3(p.x, n.y - 1 - p.y, 0)); }`,
}

var metalTextures = map[string]string{
	"look": `float4 look(texture2d<float> t, sampler s, float2 p) { return t.sample(s, float2(p.x, 1.0 - p.y), level(0.0)); }`,
	"size": `int2 size(texture2d<float> t) { return int2(t.get_width(), t.get_height()); }`,
	"fetch": `float4 fetch(texture2d<float> t, int2 p) {
int2 n = size(t);
p = clamp(p, int2(0), n - 1);
return t.read(uint2(p.x, n.y - 1 - p.y)); }`,
}

func (w *text) helper(name string, t *Type) {
	if t == nil {
		if name == "fetch" {
			w.helper("size", nil)
		}
		if w.made[name] {
			return
		}
		w.made[name] = true
		from := hlslTextures
		if w.metal {
			from = metalTextures
		}
		w.head.WriteString(from[name] + "\n")
		return
	}
	id := name + "_" + w.typ(t)
	if w.made[id] {
		return
	}
	w.made[id] = true
	switch name {
	case "same":
		w.same(t)
		return
	case "pick":
		fmt.Fprintf(&w.head, "%s pick_%[1]s(bool c, %[1]s x, %[1]s y) { if (c) { return x; } return y; }\n", w.typ(t))
		return
	case "set":
		fmt.Fprintf(&w.head, "void set_%s(inout %[1]s v, int i, %s x) {\n", w.typ(t), w.typ((&Index{X: &Lit{T: t}}).Type()))
		n := t.Rows
		for i := range n {
			switch i {
			case 0:
				fmt.Fprintf(&w.head, "if (i <= 0) v[0] = x;\n")
			case n - 1:
				fmt.Fprintf(&w.head, "else v[%d] = x;\n}\n", i)
			default:
				fmt.Fprintf(&w.head, "else if (i == %d) v[%[1]d] = x;\n", i)
			}
		}
		return
	}
	src := helpers[name]
	switch t.Kind {
	case kInt:
		if s := wholeHelpers[name]; s != "" {
			src = s
		}
	case kUint:
		src = uintHelpers[name]
	}
	if src == "" {
		panic("shade: no helper " + id)
	}
	w.head.WriteString(w.expand(src, t) + "\n")
}

// expand fills in a helper's types.
func (w *text) expand(src string, t *Type) string {
	n := t.Rows
	many := func(s string) string { return strings.TrimSuffix(strings.Repeat(s+", ", n), ", ") }
	inf := w.bitsAs("float", "0x7f800000u")
	var b strings.Builder
	for i := 0; i < len(src); {
		c := src[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_') {
			b.WriteByte(c)
			i++
			continue
		}
		j := i
		for j < len(src) && (src[j] >= 'A' && src[j] <= 'Z' || src[j] >= 'a' && src[j] <= 'z' || src[j] == '_' || src[j] >= '0' && src[j] <= '9') {
			j++
		}
		word := src[i:j]
		i = j
		switch word {
		case "T":
			word = w.typ(t)
		case "I":
			word = w.typ(vector(kInt, n))
		case "U":
			word = w.typ(vector(kUint, n))
		case "B":
			word = w.typ(vector(kBool, n))
		case "ZERO":
			word = w.typ(t) + "(" + many("0.0") + ")"
			if t.isInt() {
				word = w.typ(t) + "(" + many("0") + ")"
			}
		case "ONES":
			word = many("1.0")
		case "INFS":
			word = many(inf)
		case "NONES":
			word = many("0")
		case "IONES":
			word = many("1")
		case "UNONES":
			word = many("0u")
		case "UONES":
			word = many("1u")
		case "MOSTS":
			word = many("2147483647")
		case "LEASTS":
			word = many("int(0x80000000u)")
		case "UMOSTS":
			word = many("0xffffffffu")
		case "FMIN":
			word = w.fn("min")
		case "FMAX":
			word = w.fn("max")
		case "BITS":
			word = "asuint"
			if w.metal {
				word = "as_type<" + w.typ(vector(kUint, n)) + ">"
			}
		case "PICK":
			args, end := arguments(src, i)
			i = end
			word = w.choose(w.expand(args[0], t), w.expand(args[1], t), w.expand(args[2], t), true)
		default:
			if s, ok := strings.CutSuffix(word, "_T"); ok {
				word = s + "_" + w.typ(t)
			}
		}
		b.WriteString(word)
	}
	return b.String()
}

// arguments splits what is in the brackets at i, and returns the place behind.
func arguments(s string, i int) (args []string, end int) {
	depth, from := 0, i+1
	for ; ; i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return append(args, s[from:i]), i + 1
			}
		case ',':
			if depth == 1 {
				args = append(args, s[from:i])
				from = i + 1
			}
		}
	}
}

// same writes a function that compares two values as a whole.
func (w *text) same(t *Type) {
	n := w.typ(t)
	body := ""
	switch {
	case t.Elem != nil:
		w.helper("same", t.Elem)
		body = fmt.Sprintf("bool r = true; for (int i = 0; i < %d; i++) { r = r && same_%s(x%[3]s[i], y%[3]s[i]); } return r;", t.Len, w.typ(t.Elem), w.e(t))
	case t.Struct != nil:
		body = "bool r = true;"
		for i, f := range t.Struct.Fields {
			w.helper("same", f.Type)
			body += fmt.Sprintf(" r = r && same_%s(x.m%d, y.m%[2]d);", w.typ(f.Type), i)
		}
		body += " return r;"
	case t.isMatrix():
		var parts []string
		for i := range t.Cols {
			parts = append(parts, fmt.Sprintf("all(x[%d] == y[%[1]d])", i))
		}
		body = "return " + strings.Join(parts, " && ") + ";"
	case t.isVector():
		body = "return all(x == y);"
	default:
		body = "return x == y;"
	}
	fmt.Fprintf(&w.head, "bool same_%s(%[1]s x, %[1]s y) { %s }\n", n, body)
}
