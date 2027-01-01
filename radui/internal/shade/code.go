package shade

import (
	"math"
	"slices"
)

// The CPU's version of an effect works on [lanes] pixels at once: a register
// holds one number for each of them, and an instruction works on whole
// registers. Go has no vector instructions, but this way what an instruction
// costs to look up is shared by all pixels.
//
// Where pixels go different ways, all of them are worked out and a mask says
// for which ones a variable changes. Calls are filled in where they stand.
// There is no recursion, so that comes to an end.

// lanes is how many pixels are worked out at once: two rows of them, so that
// dFdx and dFdy have a neighbour in both directions.
const (
	rowLanes = 32
	lanes    = 2 * rowLanes
)

type vop uint8

const (
	vNop vop = iota
	vMov
	vJump      // to a|b<<16
	vJumpNone  // the same, if no lane of d is true
	vJumpFirst // the same, if lane 0 of d is false
	vSelect    // d = a ? b : c
	vAnd
	vOr
	vXor
	vAndNot // a &^ b
	vNot
	vLoad  // d = register b + a's number, of c registers
	vStore // register d + a's number, of c, = b where e is true

	vFAdd
	vFSub
	vFMul
	vFDiv
	vFMad // a*b + c
	vFMsb // a*b - c
	vFNeg
	vFMod
	vFLess
	vFLessEq
	vFEq
	vFMin
	vFMax
	vFAbs
	vFSign
	vFFloor
	vFCeil
	vFTrunc
	vFRound
	vFFract
	vFSqrt
	vFInvSqrt
	vFSin
	vFCos
	vFAtan2
	vFAsin
	vFAcos
	vFExp2
	vFLog2
	vFPow
	vFClamp
	vFMix
	vFSmooth
	vFIsNaN
	vFIsInf
	vFDx
	vFDy

	vIAdd
	vISub
	vIMul
	vIDiv
	vIMod
	vINeg
	vIShl
	vIShr
	vILess
	vILessEq
	vIEq
	vIMin
	vIMax
	vIAbs
	vISign
	vUDiv
	vUMod
	vUShr
	vULess
	vULessEq
	vUMin
	vUMax

	vFToI
	vFToU
	vIToF
	vUToF
	vToBool

	vTexture // d to d+3 = texture c at a, b
	vFetch
	vTexSize // d, d+1 = the size of texture c
)

type instr struct {
	op            vop
	d, a, b, c, e uint16
}

const (
	noMask    = 0xffff
	constBase = 0xc000 // numbers from here on are constants until the end
	maxStack  = 8192
	maxConsts = 0x3f00
	maxCode   = 1 << 18
)

// MaxCost is how much work an effect may be for one pixel, counted in
// simple operations on single numbers.
const MaxCost = 1 << 20

// Code is an effect for the CPU.
type Code struct {
	code     []instr
	consts   []uint32
	regs     int
	inputs   []input
	samplers []string // by the number of the texture
	color    [4]uint16
	Cost     int // of one pixel at most, see MaxCost
}

// Uniform is a value that comes from outside.
type Uniform struct {
	Name string
	Type string // as the language calls it
	Kind Kind
	Size int // how many numbers it has; 0 for a texture
}

// Kind is what the numbers of a uniform are.
type Kind uint8

const (
	Bool Kind = iota
	Int
	Uint
	Float
)

// Uniforms lists what an effect uses.
func (p *Program) Uniforms() (us []Uniform) {
	for _, v := range p.Inputs {
		u := Uniform{Name: v.Name, Type: v.Type.String(), Size: v.Type.size}
		switch v.Type.Kind {
		case kInt:
			u.Kind = Int
		case kUint:
			u.Kind = Uint
		case kFloat:
			u.Kind = Float
		}
		us = append(us, u)
	}
	return us
}

// input is a uniform's place.
type input struct {
	v  *Var
	at int
}

// The first registers hold the place of the pixel.
const (
	posX = iota
	posY
	firstInput
)

type gen struct {
	code   []instr
	consts []uint32
	known  map[uint32]uint16
	arrays map[*Lit][]uint16
	vars   map[*Var]variable
	slots  map[*Var]int // of textures
	top    int
	most   int
	times  int64 // that the code here runs at most
	cost   int64
	mask   uint16
	region int // changes with the mask
	last   int
	fn     *inlined
	loops  []*running
}

// variable is where a variable is. Where the mask is still that of region,
// nobody reads what it is in other lanes.
type variable struct {
	regs   []uint16
	region int
}

type inlined struct {
	result  []uint16
	region  int
	lives   uint16 // the lanes that haven't returned, or noMask
	loops   int    // around the call
	returns bool   // there is a return other than at the end
}

type running struct {
	live, on uint16 // the lanes that are in the loop, and that haven't met continue
}

func newGen() *gen {
	return &gen{
		known: map[uint32]uint16{}, arrays: map[*Lit][]uint16{}, vars: map[*Var]variable{}, slots: map[*Var]int{},
		top: firstInput, most: firstInput, times: 1, mask: noMask,
	}
}

// CPU makes the effect's code. An error is an [Error]: the effect is too much
// work.
func (p *Program) CPU() (c *Code, err error) {
	defer func() {
		switch e := recover().(type) {
		case nil:
		case *Error:
			c, err = nil, e
		default:
			panic(e)
		}
	}()
	g := newGen()
	c = &Code{}
	for _, v := range p.Inputs {
		switch {
		case v.Type.Kind == kSampler:
			g.slots[v] = len(c.samplers)
			c.samplers = append(c.samplers, v.Name)
		case v.Name == "gl_FragCoord":
			g.vars[v] = variable{regs: []uint16{posX, posY, g.constant(0), g.constant(bits(1))}}
		default:
			c.inputs = append(c.inputs, input{v, g.top})
			g.vars[v] = variable{regs: g.alloc(v.Type.size)}
		}
	}
	for _, v := range p.Globals {
		if l, ok := v.Init.(*Lit); ok && v.constant {
			g.vars[v] = variable{regs: g.literal(l)}
			continue
		}
		g.declare(v, v.Init)
	}
	color := g.alloc(4)
	g.vars[p.Main.Params[0]] = variable{regs: color}
	at := []uint16{posX, posY}
	if p.Main.Params[1].written {
		at = g.alloc(2)
		g.emit(instr{op: vMov, d: at[0], a: posX})
		g.emit(instr{op: vMov, d: at[1], a: posY})
	}
	g.vars[p.Main.Params[1]] = variable{regs: at}
	for _, r := range color {
		g.emit(instr{op: vMov, d: r, a: g.constant(0)})
	}
	g.body(p.Main, nil)
	copy(c.color[:], color)
	g.finish(c)
	return c, nil
}

func (g *gen) finish(c *Code) {
	fix := func(r *uint16) {
		if *r >= constBase && *r != noMask {
			*r = *r - constBase + uint16(g.most)
		}
	}
	for i := range g.code {
		x := &g.code[i]
		if x.op == vJump || x.op == vJumpNone || x.op == vJumpFirst {
			fix(&x.d)
			continue
		}
		fix(&x.d)
		fix(&x.a)
		fix(&x.b)
		fix(&x.c)
		fix(&x.e)
	}
	c.code, c.consts, c.regs, c.Cost = g.code, g.consts, g.most+len(g.consts), int(g.cost)
}

func tooMuch(what string) { pos{1, 1}.fail("the effect is too much work: %s", what) }

func weight(op vop) int {
	switch op {
	case vTexture:
		return 16
	case vFetch, vFSin, vFCos, vFAtan2, vFAsin, vFAcos, vFPow:
		return 8
	case vFExp2, vFLog2, vFMod, vFSmooth, vLoad, vStore:
		return 4
	}
	return 1
}

func (g *gen) emit(x instr) {
	if g.code = append(g.code, x); len(g.code) > maxCode {
		tooMuch("its functions are called in too many places")
	}
	g.cost += int64(weight(x.op)) * g.times
	if g.cost > MaxCost {
		tooMuch("its loops run too often")
	}
}

func (g *gen) alloc(n int) []uint16 {
	if g.top+n > maxStack {
		tooMuch("it needs too many variables at once")
	}
	r := make([]uint16, n)
	for i := range r {
		r[i] = uint16(g.top + i)
	}
	g.top += n
	g.most = max(g.most, g.top)
	return r
}

func (g *gen) reg() uint16 { return g.alloc(1)[0] }

func (g *gen) constant(v uint32) uint16 {
	r, ok := g.known[v]
	if !ok {
		r = g.newConst(v)
		g.known[v] = r
	}
	return r
}

func (g *gen) newConst(v uint32) uint16 {
	if len(g.consts) >= maxConsts {
		tooMuch("it has too many constants")
	}
	g.consts = append(g.consts, v)
	return uint16(constBase + len(g.consts) - 1)
}

func (g *gen) float(f float32) uint16 { return g.constant(bits(f)) }

func (g *gen) literal(l *Lit) []uint16 {
	if l.T.basic() {
		r := make([]uint16, len(l.V))
		for i, v := range l.V {
			r[i] = g.constant(v)
		}
		return r
	}
	r := g.arrays[l]
	if r == nil {
		for _, v := range l.V {
			r = append(r, g.newConst(v))
		}
		g.arrays[l] = r
	}
	return r
}

func adjacent(r []uint16) bool {
	for i := range r {
		if r[i] != r[0]+uint16(i) {
			return false
		}
	}
	return true
}

// op emits an instruction whose result goes to a new register.
func (g *gen) op(op vop, args ...uint16) uint16 {
	d := g.reg()
	g.opTo(d, op, args...)
	return d
}

func (g *gen) opTo(d uint16, op vop, args ...uint16) {
	x := instr{op: op, d: d}
	for i, a := range args {
		switch i {
		case 0:
			x.a = a
		case 1:
			x.b = a
		case 2:
			x.c = a
		}
	}
	g.emit(x)
}

func (g *gen) move(dst, src []uint16) {
	for i, d := range dst {
		if d != src[i] {
			g.emit(instr{op: vMov, d: d, a: src[i]})
		}
	}
}

func (g *gen) label() int { return len(g.code) }

func (g *gen) jump(op vop, reg uint16, to int) int {
	g.emit(instr{op: op, d: reg, a: uint16(to), b: uint16(to >> 16)})
	return len(g.code) - 1
}

func (g *gen) patch(at int) {
	g.code[at].a, g.code[at].b = uint16(len(g.code)), uint16(len(g.code)>>16)
}

func (g *gen) newRegion() {
	g.last++
	g.region = g.last
}

// under runs f with another mask.
func (g *gen) under(mask uint16, f func()) {
	m, r := g.mask, g.region
	g.mask = mask
	g.newRegion()
	f()
	g.mask, g.region = m, r
}

// lanesOf returns a register that is true for the lanes that count.
func (g *gen) lanesOf() uint16 {
	if g.mask == noMask {
		return g.constant(yes)
	}
	return g.mask
}

func (g *gen) declare(v *Var, init Expr) {
	r := g.alloc(v.Type.size)
	top := g.top
	if init == nil {
		init = zero(v.Type)
	}
	g.exprTo(init, r)
	g.top = top
	g.vars[v] = variable{r, g.region}
}

// body fills in a function whose parameters are there.
func (g *gen) body(f *Func, result []uint16) {
	in := &inlined{result: result, region: g.region, lives: noMask, loops: len(g.loops)}
	b := f.Body
	if n := len(b); n > 0 {
		if _, ok := b[n-1].(*Return); ok {
			b = b[:n-1]
		}
	}
	top := g.top
	if returnsAnywhere(b) {
		in.returns = true
		in.lives = g.reg()
		g.opTo(in.lives, vMov, g.lanesOf())
		g.move(result, g.literal(zero(f.Result)))
	}
	old := g.fn
	g.fn = in
	g.block(f.Body)
	g.fn, g.top = old, top
}

func (g *gen) block(b []Stmt) {
	top, mask, region := g.top, g.mask, g.region
	var ends []int
	for i, s := range b {
		g.stmt(s)
		if i == len(b)-1 {
			break
		}
		// Some lanes may be through with this block now.
		brk, cont, ret := escapes(s)
		if !brk && !cont && !ret {
			continue
		}
		m := g.reg()
		g.opTo(m, vMov, g.lanesOf())
		if n := len(g.loops); brk || cont || ret && n > g.fn.loops {
			l := g.loops[n-1]
			g.opTo(m, vAnd, m, l.live)
			if l.on != noMask {
				g.opTo(m, vAnd, m, l.on)
			}
		}
		if ret && g.fn.lives != noMask {
			g.opTo(m, vAnd, m, g.fn.lives)
		}
		ends = append(ends, g.jump(vJumpNone, m, 0))
		g.mask = m
		g.newRegion()
	}
	for _, e := range ends {
		g.patch(e)
	}
	g.top, g.mask, g.region = top, mask, region
}

// escapes reports whether a statement can end the turn of the loop around it,
// the loop, or the function.
func escapes(s Stmt) (brk, cont, ret bool) {
	in := func(b []Stmt) {
		for _, s := range b {
			x, y, z := escapes(s)
			brk, cont, ret = brk || x, cont || y, ret || z
		}
	}
	switch s := s.(type) {
	case *Break:
		return true, false, false
	case *Continue:
		return false, true, false
	case *Return:
		return false, false, true
	case *If:
		in(s.Then)
		in(s.Else)
	case *Loop:
		in(s.Body)
		brk, cont = false, false
	}
	return
}

func (g *gen) stmt(s Stmt) {
	switch s := s.(type) {
	case *Declare:
		if l, ok := s.Init.(*Lit); ok && s.Var.constant {
			g.vars[s.Var] = variable{g.literal(l), g.region}
			return
		}
		g.declare(s.Var, s.Init)
		return
	}
	top := g.top
	defer func() { g.top = top }()
	switch s := s.(type) {
	case *Assign:
		g.assign(s.To, s.X)
	case *Perform:
		g.perform(s)
	case *If:
		c := g.expr(s.Cond)[0]
		m := c
		if g.mask != noMask {
			m = g.op(vAnd, c, g.mask)
		}
		if len(s.Then) > 0 {
			end := g.jump(vJumpNone, m, 0)
			g.under(m, func() { g.block(s.Then) })
			g.patch(end)
		}
		if len(s.Else) > 0 {
			n := g.op(vAndNot, g.lanesOf(), c)
			end := g.jump(vJumpNone, n, 0)
			g.under(n, func() { g.block(s.Else) })
			g.patch(end)
		}
	case *Loop:
		g.loop(s)
	case *Break:
		l := g.loops[len(g.loops)-1]
		g.opTo(l.live, vAndNot, l.live, g.lanesOf())
	case *Continue:
		l := g.loops[len(g.loops)-1]
		g.opTo(l.on, vAndNot, l.on, g.lanesOf())
	case *Return:
		if s.X != nil {
			if g.mask == noMask || g.region == g.fn.region {
				r := g.expr(s.X)
				g.move(g.fn.result, r)
			} else {
				for i, r := range g.expr(s.X) {
					g.opTo(g.fn.result[i], vSelect, g.mask, r, g.fn.result[i])
				}
			}
		}
		if g.fn.lives != noMask {
			m := g.lanesOf()
			g.opTo(g.fn.lives, vAndNot, g.fn.lives, m)
			for _, l := range g.loops[g.fn.loops:] {
				g.opTo(l.live, vAndNot, l.live, m)
			}
		}
	}
}

func (g *gen) loop(s *Loop) {
	times := g.times
	g.times = min(times*int64(s.Max), MaxCost+1)
	defer func() { g.times = times }()
	if s.Even {
		start := g.label()
		top := g.top
		end := g.jump(vJumpFirst, g.expr(s.Cond)[0], 0)
		g.top = top
		g.block(s.Body)
		g.block(s.Next)
		g.jump(vJump, 0, start)
		g.patch(end)
		return
	}
	l := &running{live: g.reg(), on: noMask}
	g.opTo(l.live, vMov, g.lanesOf())
	for _, b := range s.Body {
		if _, cont, _ := escapes(b); cont {
			l.on = g.reg()
			break
		}
	}
	start := g.label()
	g.loops = append(g.loops, l)
	var end int
	g.under(l.live, func() {
		top := g.top
		// What Head declares is for Cond.
		for _, x := range s.Head {
			g.stmt(x)
		}
		c := g.expr(s.Cond)[0]
		g.opTo(l.live, vAnd, l.live, c)
		end = g.jump(vJumpNone, l.live, 0)
		g.top = top
		if l.on != noMask {
			g.opTo(l.on, vMov, l.live)
		}
	})
	// The body has a mask of its own, since live changes on the way.
	m := g.reg()
	g.opTo(m, vMov, l.live)
	g.under(m, func() { g.block(s.Body) })
	g.under(l.live, func() { g.block(s.Next) })
	g.jump(vJump, 0, start)
	g.patch(end)
	g.loops = g.loops[:len(g.loops)-1]
}

// assign changes a variable or a part of it.
func (g *gen) assign(to, x Expr) {
	v := root(to)
	safe := true // x doesn't read v
	each(x, func(e Expr) bool {
		switch e := e.(type) {
		case *Ref:
			safe = safe && e.Var != v
		case *Apply:
			safe = safe && v.place != pGlobal
		}
		return safe
	})
	info := g.vars[v]
	masked := g.mask != noMask && info.region != g.region
	regs, off := g.locate(to)
	if off != noMask {
		m := g.constant(yes)
		if masked {
			m = g.mask
		}
		src := g.expr(x)
		base := info.regs[0]
		for i, r := range regs {
			o := off
			if r != 0 {
				o = g.op(vIAdd, off, g.constant(uint32(r)))
			}
			g.emit(instr{op: vStore, d: base, a: o, b: src[i], c: uint16(len(info.regs)), e: m})
		}
		return
	}
	if !masked && safe {
		g.exprTo(x, regs)
		return
	}
	src := g.expr(x)
	if !safe {
		// a.xy = a.yx: nothing may be overwritten before it is read.
		for i, r := range src {
			if j := slices.Index(regs, r); j >= 0 && j < i {
				src = g.copyOf(src)
				break
			}
		}
	}
	if !masked {
		g.move(regs, src)
		return
	}
	for i, r := range regs {
		g.opTo(r, vSelect, g.mask, src[i], r)
	}
}

func (g *gen) copyOf(src []uint16) []uint16 {
	r := g.alloc(len(src))
	g.move(r, src)
	return r
}

// locate finds the part of a variable that e is. If numbers in brackets
// decide that, off is the register of what they come to, and the parts are
// counted from the variable's first register.
func (g *gen) locate(e Expr) (regs []uint16, off uint16) {
	switch e := e.(type) {
	case *Ref:
		return g.vars[e.Var].regs, noMask
	case *Member:
		f := e.X.Type().Struct.Fields[e.N]
		regs, off = g.locate(e.X)
		return regs[f.at:][:f.Type.size], off
	case *Swizzle:
		regs, off = g.locate(e.X)
		return pick(regs, e.At), off
	case *Index:
		regs, off = g.locate(e.X)
		t := e.X.Type()
		size := e.Type().size
		n := t.size / size
		if l, ok := e.I.(*Lit); ok {
			k := min(max(int(int32(l.V[0])), 0), n-1)
			return regs[k*size:][:size], off
		}
		i := g.expr(e.I)[0]
		i = g.op(vIMin, i, g.constant(uint32(n-1)))
		i = g.op(vIMax, i, g.constant(0))
		if size > 1 {
			i = g.op(vIMul, i, g.constant(uint32(size)))
		}
		if off == noMask {
			// From here on parts are counted.
			first := g.vars[root(e)].regs[0]
			rel := make([]uint16, len(regs))
			for j := range regs {
				rel[j] = regs[j] - first
			}
			regs, off = rel, i
		} else {
			off = g.op(vIAdd, off, i)
		}
		return regs[:size], off
	}
	panic("shade: not a place")
}

func pick(r []uint16, at []uint8) []uint16 {
	o := make([]uint16, len(at))
	for i, a := range at {
		o[i] = r[a]
	}
	return o
}

func (g *gen) apply(f *Func, args []Expr, result []uint16) {
	params := make([][]uint16, len(args))
	for i, a := range args {
		v := f.Params[i]
		if v.Type.Kind == kSampler {
			g.slots[v] = g.slots[a.(*Ref).Var]
			continue
		}
		params[i] = g.expr(a)
		if v.written {
			params[i] = g.copyOf(params[i])
		}
	}
	for i, r := range params {
		if r != nil {
			g.vars[f.Params[i]] = variable{r, g.region}
		}
	}
	g.body(f, result)
}

func (g *gen) perform(s *Perform) {
	f := s.F
	type back struct {
		to, from []uint16
		v        *Var
	}
	var backs []back
	params := make([][]uint16, len(s.Args))
	for i, a := range s.Args {
		v := f.Params[i]
		if v.Type.Kind == kSampler {
			g.slots[v] = g.slots[a.(*Ref).Var]
			continue
		}
		params[i] = g.alloc(v.Type.size)
		if v.in {
			g.exprTo(a, params[i])
		} else {
			g.move(params[i], g.literal(zero(v.Type)))
		}
		if v.out {
			w := a.(*Ref).Var
			backs = append(backs, back{g.vars[w].regs, params[i], w})
		}
	}
	for i, r := range params {
		if r != nil {
			g.vars[f.Params[i]] = variable{r, g.region}
		}
	}
	var result []uint16
	if s.Dst != nil {
		result = g.vars[s.Dst].regs
	}
	g.body(f, result)
	for _, b := range backs {
		if g.mask == noMask || g.vars[b.v].region == g.region {
			g.move(b.to, b.from)
			continue
		}
		for i, r := range b.to {
			g.opTo(r, vSelect, g.mask, b.from[i], r)
		}
	}
}

func (g *gen) expr(e Expr) []uint16 {
	switch e := e.(type) {
	case *Lit:
		return g.literal(e)
	case *Ref:
		return g.vars[e.Var].regs
	case *Swizzle:
		return pick(g.expr(e.X), e.At)
	case *Member:
		f := e.X.Type().Struct.Fields[e.N]
		return g.expr(e.X)[f.at:][:f.Type.size]
	case *Index:
		size := e.Type().size
		if l, ok := e.I.(*Lit); ok {
			n := e.X.Type().size / size
			k := min(max(int(int32(l.V[0])), 0), n-1)
			return g.expr(e.X)[k*size:][:size]
		}
	case *Build:
		var r []uint16
		for _, a := range e.Args {
			r = append(r, g.expr(a)...)
		}
		return r
	case *Diagonal:
		x := g.expr(e.X)
		n, from := e.T.Rows, e.X.Type().Rows
		r := make([]uint16, 0, n*n)
		for c := range n {
			for i := range n {
				switch {
				case from == 1 && c == i:
					r = append(r, x[0])
				case from > 1 && c < from && i < from:
					r = append(r, x[c*from+i])
				case from > 1 && c == i:
					r = append(r, g.float(1))
				default:
					r = append(r, g.constant(0))
				}
			}
		}
		return r
	case *Call:
		if e.Op == oTranspose {
			x := g.expr(e.Args[0])
			n := e.T.Rows
			r := make([]uint16, n*n)
			for i := range r {
				r[i] = x[i%n*n+i/n]
			}
			return r
		}
	}
	r := g.alloc(e.Type().size)
	g.exprTo(e, r)
	return r
}

// exprTo works e out in the registers dst, which e doesn't read.
func (g *gen) exprTo(e Expr, dst []uint16) {
	top := g.top
	defer func() { g.top = top }()
	at := func(r []uint16, i int) uint16 {
		if len(r) == 1 {
			return r[0]
		}
		return r[i]
	}
	switch e := e.(type) {
	case *Build:
		n := 0
		for _, a := range e.Args {
			s := a.Type().size
			g.exprTo(a, dst[n:][:s])
			n += s
		}
	case *Index:
		if _, ok := e.I.(*Lit); ok {
			break
		}
		g.load(e, dst)
		return
	case *Unary:
		x := g.expr(e.X)
		op := vNot
		if e.Op == oNeg {
			op = vINeg
			if e.X.Type().Kind == kFloat {
				op = vFNeg
			}
		}
		for i, d := range dst {
			g.opTo(d, op, x[i])
		}
		return
	case *Binary:
		k := e.X.Type().Kind
		if k == kFloat && (e.Op == oAdd || e.Op == oSub) {
			// The most usual pair, in one step.
			if m, ok := e.X.(*Binary); ok && m.Op == oMul {
				a, b, c := g.expr(m.X), g.expr(m.Y), g.expr(e.Y)
				op := vFMad
				if e.Op == oSub {
					op = vFMsb
				}
				for i, d := range dst {
					g.opTo(d, op, at(a, i), at(b, i), at(c, i))
				}
				return
			}
			if m, ok := e.Y.(*Binary); ok && m.Op == oMul && e.Op == oAdd {
				c, a, b := g.expr(e.X), g.expr(m.X), g.expr(m.Y)
				for i, d := range dst {
					g.opTo(d, vFMad, at(a, i), at(b, i), at(c, i))
				}
				return
			}
		}
		x, y := g.expr(e.X), g.expr(e.Y)
		op := binaryOp(e.Op, k)
		for i, d := range dst {
			if e.Op == oNotEq {
				g.opTo(d, op, at(x, i), at(y, i))
				g.opTo(d, vNot, d)
				continue
			}
			g.opTo(d, op, at(x, i), at(y, i))
		}
		return
	case *Mul:
		g.product(e, dst)
		return
	case *Equal:
		x, y := g.expr(e.X), g.expr(e.Y)
		var kinds []scalar
		kindsOf(e.X.Type(), &kinds)
		d := dst[0]
		for i := range x {
			r := d
			if i > 0 {
				r = g.reg()
			}
			g.opTo(r, binaryOp(oEq, kinds[i]), x[i], y[i])
			if i > 0 {
				g.opTo(d, vAnd, d, r)
			}
		}
		if e.Not {
			g.opTo(d, vNot, d)
		}
		return
	case *Convert:
		x := g.expr(e.X)
		for i, d := range dst {
			g.convert(d, x[i], e.X.Type().Kind, e.T.Kind)
		}
		return
	case *Choose:
		c := g.expr(e.If)[0]
		x, y := g.expr(e.X), g.expr(e.Y)
		for i, d := range dst {
			g.opTo(d, vSelect, c, x[i], y[i])
		}
		return
	case *Apply:
		g.apply(e.F, e.Args, dst)
		return
	case *Call:
		if e.Op != oTranspose {
			g.call(e, dst)
			return
		}
	}
	if _, ok := e.(*Build); !ok {
		g.move(dst, g.expr(e))
	}
}

// kindsOf lists what each scalar of a type is.
func kindsOf(t *Type, k *[]scalar) {
	switch {
	case t.Elem != nil:
		for range t.Len {
			kindsOf(t.Elem, k)
		}
	case t.Struct != nil:
		for _, f := range t.Struct.Fields {
			kindsOf(f.Type, k)
		}
	default:
		for range t.size {
			*k = append(*k, t.Kind)
		}
	}
}

// load reads an element whose number is only known when the code runs.
func (g *gen) load(e *Index, dst []uint16) {
	if v := root(e); v != nil && adjacent(g.vars[v].regs) {
		all := g.vars[v].regs
		regs, off := g.locate(e)
		for i, d := range dst {
			o := off
			if regs[i] != 0 {
				o = g.op(vIAdd, off, g.constant(uint32(regs[i])))
			}
			g.emit(instr{op: vLoad, d: d, a: o, b: all[0], c: uint16(len(all))})
		}
		return
	}
	x := g.expr(e.X)
	if !adjacent(x) {
		x = g.copyOf(x)
	}
	size := len(dst)
	n := len(x) / size
	i := g.op(vIMin, g.expr(e.I)[0], g.constant(uint32(n-1)))
	i = g.op(vIMax, i, g.constant(0))
	if size > 1 {
		i = g.op(vIMul, i, g.constant(uint32(size)))
	}
	for j, d := range dst {
		o := i
		if j > 0 {
			o = g.op(vIAdd, i, g.constant(uint32(j)))
		}
		g.emit(instr{op: vLoad, d: d, a: o, b: x[0], c: uint16(len(x))})
	}
}

func binaryOp(op opcode, k scalar) vop {
	i := 0
	switch k {
	case kInt:
		i = 1
	case kUint:
		i = 2
	case kBool:
		i = 3
	}
	v := map[opcode][4]vop{
		oAdd: {vFAdd, vIAdd, vIAdd}, oSub: {vFSub, vISub, vISub}, oMul: {vFMul, vIMul, vIMul}, oDiv: {vFDiv, vIDiv, vUDiv},
		oMod: {vFMod, vIMod, vUMod}, oAnd: {vAnd, vAnd, vAnd, vAnd}, oOr: {vOr, vOr, vOr, vOr}, oXor: {vXor, vXor, vXor, vXor},
		oShl: {0, vIShl, vIShl}, oShr: {0, vIShr, vUShr}, oLess: {vFLess, vILess, vULess}, oLessEq: {vFLessEq, vILessEq, vULessEq},
		oEq: {vFEq, vIEq, vIEq, vIEq}, oNotEq: {vFEq, vIEq, vIEq, vIEq}, oMin: {vFMin, vIMin, vUMin}, oMax: {vFMax, vIMax, vUMax},
	}[op][i]
	if v == vNop {
		panic("shade: no such operation")
	}
	return v
}

func (g *gen) convert(d, x uint16, from, to scalar) {
	switch {
	case from == kBool && to == kFloat:
		g.opTo(d, vAnd, x, g.float(1))
	case from == kBool:
		g.opTo(d, vAnd, x, g.constant(1))
	case to == kBool && from == kFloat:
		g.opTo(d, vFEq, x, g.constant(0))
		g.opTo(d, vNot, d)
	case to == kBool:
		g.opTo(d, vToBool, x)
	case from == kFloat && to == kInt:
		g.opTo(d, vFToI, x)
	case from == kFloat && to == kUint:
		g.opTo(d, vFToU, x)
	case from == kInt && to == kFloat:
		g.opTo(d, vIToF, x)
	case from == kUint && to == kFloat:
		g.opTo(d, vUToF, x)
	default:
		g.opTo(d, vMov, x)
	}
}

// sum adds up products of floats.
func (g *gen) sum(d uint16, n int, pair func(i int) (a, b uint16)) {
	for i := range n {
		a, b := pair(i)
		if i == 0 {
			g.opTo(d, vFMul, a, b)
		} else {
			g.opTo(d, vFMad, a, b, d)
		}
	}
}

func (g *gen) product(e *Mul, dst []uint16) {
	x, y := g.expr(e.X), g.expr(e.Y)
	a, b := e.X.Type(), e.Y.Type()
	n := max(a.Cols, b.Cols)
	switch {
	case a.isMatrix() && b.isMatrix():
		for i, d := range dst {
			g.sum(d, n, func(k int) (uint16, uint16) { return x[k*n+i%n], y[i/n*n+k] })
		}
	case a.isMatrix():
		for i, d := range dst {
			g.sum(d, n, func(k int) (uint16, uint16) { return x[k*n+i], y[k] })
		}
	default:
		for i, d := range dst {
			g.sum(d, n, func(k int) (uint16, uint16) { return x[k], y[i*n+k] })
		}
	}
}

var simple = map[opcode]vop{
	oAbs: vFAbs, oSign: vFSign, oFloor: vFFloor, oCeil: vFCeil, oTrunc: vFTrunc, oRound: vFRound, oFract: vFFract,
	oSqrt: vFSqrt, oInvSqrt: vFInvSqrt, oSin: vFSin, oCos: vFCos, oAsin: vFAsin, oAcos: vFAcos,
	oExp2: vFExp2, oLog2: vFLog2, oPow: vFPow, oMin: vFMin, oMax: vFMax, oMod: vFMod, oAtan2: vFAtan2,
	oClamp: vFClamp, oMix: vFMix, oSmooth: vFSmooth, oIsNaN: vFIsNaN, oIsInf: vFIsInf, oDx: vFDx, oDy: vFDy, oSame: vMov,
}

func (g *gen) call(e *Call, dst []uint16) {
	switch e.Op {
	case oTexture, oFetch, oTexSize:
		slot := uint16(g.slots[e.Args[0].(*Ref).Var])
		n := e.T.size
		d := dst
		if !adjacent(d) {
			d = g.alloc(n)
		}
		x := instr{op: vTexSize, d: d[0], c: slot}
		if e.Op != oTexSize {
			at := g.expr(e.Args[1])
			x.op, x.a, x.b = vTexture, at[0], at[1]
			if e.Op == oFetch {
				x.op = vFetch
			}
		}
		g.emit(x)
		g.move(dst, d)
		return
	}
	var args [3][]uint16
	for i, a := range e.Args {
		args[i] = g.expr(a)
	}
	x, y, z := args[0], args[1], args[2]
	k := e.Args[0].Type().Kind
	switch e.Op {
	case oDot:
		g.sum(dst[0], len(x), func(i int) (uint16, uint16) { return x[i], y[i] })
	case oLength:
		if len(x) == 1 {
			g.opTo(dst[0], vFAbs, x[0])
			return
		}
		g.sum(dst[0], len(x), func(i int) (uint16, uint16) { return x[i], x[i] })
		g.opTo(dst[0], vFSqrt, dst[0])
	case oNormalize:
		if len(x) == 1 {
			g.opTo(dst[0], vFSign, x[0])
			return
		}
		r := g.reg()
		g.sum(r, len(x), func(i int) (uint16, uint16) { return x[i], x[i] })
		g.opTo(r, vFInvSqrt, r)
		for i, d := range dst {
			g.opTo(d, vFMul, x[i], r)
		}
	case oCross:
		for i, d := range dst {
			j, k := (i+1)%3, (i+2)%3
			r := g.op(vFMul, x[k], y[j])
			g.opTo(d, vFMsb, x[j], y[k], r)
		}
	case oAny, oAll:
		op := vOr
		if e.Op == oAll {
			op = vAnd
		}
		g.opTo(dst[0], op, x[0], x[1])
		for _, r := range x[2:] {
			g.opTo(dst[0], op, dst[0], r)
		}
	case oTan:
		for i, d := range dst {
			g.opTo(d, vFDiv, g.op(vFSin, x[i]), g.op(vFCos, x[i]))
		}
	case oAtan:
		for i, d := range dst {
			g.opTo(d, vFAtan2, x[i], g.float(1))
		}
	case oExp:
		for i, d := range dst {
			g.opTo(d, vFMul, x[i], g.float(math.Log2E))
			g.opTo(d, vFExp2, d)
		}
	case oLog:
		for i, d := range dst {
			g.opTo(d, vFLog2, x[i])
			g.opTo(d, vFMul, d, g.float(math.Ln2))
		}
	case oStep:
		for i, d := range dst {
			g.opTo(d, vFLess, y[i], x[i])
			g.opTo(d, vAndNot, g.float(1), d)
		}
	default:
		whole := k == kInt || k == kUint
		for i, d := range dst {
			switch {
			case whole && e.Op == oAbs:
				g.opTo(d, vIAbs, x[i])
			case whole && e.Op == oSign:
				g.opTo(d, vISign, x[i])
			case whole && (e.Op == oMin || e.Op == oMax):
				g.opTo(d, binaryOp(e.Op, k), x[i], y[i])
			case whole && e.Op == oClamp:
				r := g.op(binaryOp(oMax, k), x[i], y[i])
				g.opTo(d, binaryOp(oMin, k), r, z[i])
			case len(e.Args) == 1:
				g.opTo(d, simple[e.Op], x[i])
			case len(e.Args) == 2:
				g.opTo(d, simple[e.Op], x[i], y[i])
			default:
				g.opTo(d, simple[e.Op], x[i], y[i], z[i])
			}
		}
	}
}

// fold works e out at once if all that it is made from is constant.
func (p *parser) fold(e Expr, from ...Expr) Expr {
	size := 0
	for _, x := range from {
		l, ok := x.(*Lit)
		if !ok {
			return e
		}
		size += len(l.V)
	}
	if c, ok := e.(*Call); ok && (c.Op == oDx || c.Op == oDy) {
		return e
	}
	if b, ok := e.(*Build); ok {
		l := &Lit{T: b.T, V: make([]uint32, 0, size)}
		for _, x := range from {
			l.V = append(l.V, x.(*Lit).V...)
		}
		return l
	}
	g := newGen()
	var c Code
	regs := slices.Clone(g.expr(e))
	g.finish(&c)
	for i, r := range regs {
		if r >= constBase {
			regs[i] = r - constBase + uint16(g.most)
		}
	}
	m := c.machine()
	m.run(c.code)
	l := &Lit{T: e.Type()}
	for _, r := range regs {
		l.V = append(l.V, m.regs[r][0])
	}
	return l
}
