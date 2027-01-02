//go:build ignore

// This program writes transforms_amd64.s and transforms_arm64.s, together
// with gen_neon.go, which encodes the instructions of the latter.
//
// It compiles the transforms of the decoders from their Go sources: functions
// of int32 numbers that read t[k*step], calculate, and set t[k*step]. The
// vector versions do the same for as many columns at once as a register has
// 32-bit lanes, so nothing about the transforms is written twice.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math/bits"
	"os"
	"slices"
	"strconv"
	"strings"
)

// target is a kind of processor.
type target struct {
	arm   bool
	lanes int // 32-bit lanes of a register
	regs  int
}

// compiler writes one function. Values live in registers and go to the stack
// when those run out, the one that wasn't used for the longest time first.
type compiler struct {
	target
	out    *strings.Builder
	consts map[string]int64 // of the source
	stride int              // bytes from a row to the next

	inReg  []string // what each register holds, "" for nothing
	used   []int    // when it was used last
	clock  int
	dirty  []bool // no copy of it in memory
	slots  map[string]int
	frame  int // slots at most
	number int // of temporary values
	inputs map[string]int
	keep   bool // the results stay in registers, as "out0" and so on
}

func (c *compiler) line(format string, args ...any) {
	c.out.WriteString("\t" + fmt.Sprintf(format, args...) + "\n")
}

func (c *compiler) reg(i int) string {
	switch {
	case c.arm:
		return fmt.Sprintf("v%d.4s", i)
	case c.lanes == 8:
		return fmt.Sprintf("Y%d", i)
	}
	return fmt.Sprintf("X%d", i)
}

// move writes a load or a store of a register.
func (c *compiler) move(store bool, r int, base string, offset int) {
	if c.arm {
		op := "ldr"
		if store {
			op = "str"
		}
		c.line("@ %s q%d, [%s, #%d]", op, r, base, offset)
		return
	}
	address := fmt.Sprintf("%d(%s)", offset, base)
	if store {
		c.line("VMOVDQU %s, %s", c.reg(r), address)
	} else {
		c.line("VMOVDQU %s, %s", address, c.reg(r))
	}
}

// Registers: dst and src on both, and the stack.
func (c *compiler) dst() string {
	if c.arm {
		return "x0"
	}
	return "DI"
}

func (c *compiler) src() string {
	if c.arm {
		return "x1"
	}
	return "SI"
}

func (c *compiler) slot(name string, store bool, r int) {
	i, ok := c.slots[name]
	if !ok {
		taken := map[int]bool{}
		for _, j := range c.slots {
			taken[j] = true
		}
		for taken[i] {
			i++
		}
		c.slots[name] = i
		c.frame = max(c.frame, i+1)
	}
	if c.arm {
		c.move(store, r, "x2", 16*i) // the stack pointer plus 8, rounded
	} else {
		c.move(store, r, "SP", 4*c.lanes*i)
	}
}

// alloc returns a free register for a value.
func (c *compiler) alloc(name string, pinned ...int) int {
	best := -1
	for i, v := range c.inReg {
		if slices.Contains(pinned, i) {
			continue
		}
		if v == "" {
			best = i
			break
		}
		if best < 0 || c.used[i] < c.used[best] {
			best = i
		}
	}
	if v := c.inReg[best]; v != "" && c.dirty[best] {
		c.slot(v, true, best)
	}
	c.inReg[best], c.dirty[best] = name, false
	c.touch(best)
	return best
}

func (c *compiler) touch(r int) {
	c.clock++
	c.used[r] = c.clock
}

// use returns the register of a value, which it loads if needed.
func (c *compiler) use(name string, pinned ...int) int {
	if i := slices.Index(c.inReg, name); i >= 0 {
		c.touch(i)
		return i
	}
	r := c.alloc(name, pinned...)
	if v, ok := strings.CutPrefix(name, "#"); ok {
		if c.arm {
			c.line("MOVD $%s, R3", v)
			c.line("@ dup v%d.4s, w3", r)
		} else {
			c.line("VPBROADCASTD const<>+%d(SB), %s", 4*constant(v), c.reg(r))
		}
		return r
	}
	if _, ok := c.slots[name]; !ok {
		if row, ok := c.inputs[name]; ok {
			c.move(false, r, c.src(), row*c.stride)
			return r
		}
		panic("no value " + name)
	}
	c.slot(name, false, r)
	return r
}

// constants of the amd64 file, in their order.
var constants []string

func constant(v string) int {
	i := slices.Index(constants, v)
	if i < 0 {
		i = len(constants)
		constants = append(constants, v)
	}
	return i
}

// op calculates a value from others.
func (c *compiler) op(kind token.Token, a, b string) string {
	x := c.use(a)
	y := c.use(b, x)
	name := c.temp()
	d := c.alloc(name, x, y)
	c.dirty[d] = true
	if c.arm {
		op := map[token.Token]string{token.ADD: "add", token.SUB: "sub", token.MUL: "mul", token.OR: "orr", token.AND_NOT: "bic"}[kind]
		format := "@ %s %s, %s, %s"
		text := fmt.Sprintf(format, op, c.reg(d), c.reg(x), c.reg(y))
		if op == "orr" || op == "bic" {
			text = strings.ReplaceAll(text, ".4s", ".16b")
		}
		c.line("%s", text)
	} else {
		op := map[token.Token]string{token.ADD: "VPADDD", token.SUB: "VPSUBD", token.MUL: "VPMULLD", token.OR: "VPOR", token.AND_NOT: "VPANDN"}[kind]
		if kind == token.AND_NOT {
			x, y = y, x
		}
		c.line("%s %s, %s, %s", op, c.reg(y), c.reg(x), c.reg(d))
	}
	c.drop(a)
	c.drop(b)
	return name
}

func (c *compiler) shift(left bool, a string, n int) string {
	if n == 0 {
		return a
	}
	x := c.use(a)
	name := c.temp()
	d := c.alloc(name, x)
	c.dirty[d] = true
	switch {
	case c.arm && left:
		c.line("@ shl %s, %s, #%d", c.reg(d), c.reg(x), n)
	case c.arm:
		c.line("@ sshr %s, %s, #%d", c.reg(d), c.reg(x), n)
	case left:
		c.line("VPSLLD $%d, %s, %s", n, c.reg(x), c.reg(d))
	default:
		c.line("VPSRAD $%d, %s, %s", n, c.reg(x), c.reg(d))
	}
	c.drop(a)
	return name
}

func (c *compiler) temp() string {
	c.number++
	return fmt.Sprintf("%%%d", c.number)
}

// drop frees the register of a temporary value, which has one use.
func (c *compiler) drop(name string) {
	if strings.HasPrefix(name, "%") {
		if i := slices.Index(c.inReg, name); i >= 0 {
			c.inReg[i] = ""
		}
		delete(c.slots, name)
	}
}

// constant evaluates an expression that is a constant.
func (c *compiler) constant(e ast.Expr) (int64, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		v, err := strconv.ParseInt(e.Value, 0, 64)
		return v, err == nil
	case *ast.Ident:
		v, ok := c.consts[e.Name]
		return v, ok
	case *ast.ParenExpr:
		return c.constant(e.X)
	case *ast.UnaryExpr:
		v, ok := c.constant(e.X)
		return -v, ok && e.Op == token.SUB
	case *ast.BinaryExpr:
		a, ok1 := c.constant(e.X)
		b, ok2 := c.constant(e.Y)
		if !ok1 || !ok2 {
			return 0, false
		}
		switch e.Op {
		case token.ADD:
			return a + b, true
		case token.SUB:
			return a - b, true
		case token.MUL:
			return a * b, true
		case token.QUO:
			return a / b, true
		case token.SHL:
			return a << b, true
		}
	}
	return 0, false
}

// expr calculates an expression and returns the name of its value.
func (c *compiler) expr(e ast.Expr) string {
	if v, ok := c.constant(e); ok {
		return fmt.Sprintf("#%d", v)
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return c.expr(e.X)
	case *ast.Ident:
		return e.Name
	case *ast.UnaryExpr:
		if e.Op == token.SUB {
			return c.op(token.SUB, "#0", c.expr(e.X))
		}
	case *ast.BinaryExpr:
		if v, ok := c.constant(e.Y); ok {
			switch {
			case e.Op == token.SHR || e.Op == token.SHL:
				return c.shift(e.Op == token.SHL, c.expr(e.X), int(v))
			case e.Op == token.MUL && v > 0 && v&(v-1) == 0:
				return c.shift(true, c.expr(e.X), bits.TrailingZeros64(uint64(v)))
			}
		}
		a := c.expr(e.X)
		return c.op(e.Op, a, c.expr(e.Y))
	}
	panic(fmt.Sprintf("can't compile %T", e))
}

// row returns k of t[k*step].
func (c *compiler) row(e ast.Expr) (int, bool) {
	x, ok := e.(*ast.IndexExpr)
	if !ok {
		return 0, false
	}
	switch i := x.Index.(type) {
	case *ast.BasicLit:
		return 0, i.Value == "0"
	case *ast.Ident:
		return 1, i.Name == "step"
	case *ast.BinaryExpr:
		k, ok := c.constant(i.X)
		return int(k), ok && i.Op == token.MUL
	}
	return 0, false
}

func (c *compiler) stmt(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.DeclStmt:
		c.addConsts(s.Decl.(*ast.GenDecl))
		return
	case *ast.AssignStmt:
		if id, ok := s.Lhs[0].(*ast.Ident); ok && id.Name == "_" {
			return
		}
		var values []string
		for i, e := range s.Rhs {
			if k, ok := c.row(e); ok && c.keep {
				values = append(values, fmt.Sprintf("in%d", k))
				continue
			} else if ok {
				c.inputs[s.Lhs[i].(*ast.Ident).Name] = k
				values = append(values, "")
				continue
			}
			if s.Tok == token.ADD_ASSIGN || s.Tok == token.SUB_ASSIGN {
				op := token.ADD
				if s.Tok == token.SUB_ASSIGN {
					op = token.SUB
				}
				values = append(values, c.op(op, s.Lhs[i].(*ast.Ident).Name, c.expr(e)))
				continue
			}
			values = append(values, c.expr(e))
		}
		for i, v := range values {
			if v == "" {
				continue
			}
			if k, ok := c.row(s.Lhs[i]); ok && c.keep {
				c.assign(fmt.Sprintf("out%d", k), v)
				continue
			} else if ok {
				c.move(true, c.use(v), c.dst(), k*c.stride)
				c.drop(v)
				continue
			}
			c.assign(s.Lhs[i].(*ast.Ident).Name, v)
		}
		return
	}
	panic(fmt.Sprintf("can't compile %T", s))
}

// flatten returns statements without the blocks around them. No two blocks
// use a name in ways that would matter.
func flatten(list []ast.Stmt) (all []ast.Stmt) {
	for _, s := range list {
		if b, ok := s.(*ast.BlockStmt); ok {
			all = append(all, flatten(b.List)...)
		} else {
			all = append(all, s)
		}
	}
	return all
}

// reads reports whether an expression has a variable.
func reads(e ast.Expr, name string) (found bool) {
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			found = true
		}
		return !found
	})
	return found
}

// forget frees the registers and slots of variables that the statements left
// don't read before they set them.
func (c *compiler) forget(rest []ast.Stmt) {
	needed := func(name string) bool {
		for _, s := range rest {
			a, ok := s.(*ast.AssignStmt)
			if !ok {
				continue
			}
			for _, e := range a.Rhs {
				if reads(e, name) {
					return true
				}
			}
			for _, e := range a.Lhs {
				if reads(e, name) {
					return a.Tok != token.ASSIGN && a.Tok != token.DEFINE
				}
			}
		}
		return false
	}
	for i, v := range c.inReg {
		if v != "" && v[0] != '#' && !(c.keep && strings.HasPrefix(v, "out")) && !needed(v) {
			c.inReg[i] = ""
		}
	}
	for v := range c.slots {
		if !needed(v) {
			delete(c.slots, v)
		}
	}
}

// assign gives a value a name.
func (c *compiler) assign(name, v string) {
	if !strings.HasPrefix(v, "%") {
		// A copy of a variable.
		if strings.HasPrefix(v, "in") && c.keep {
			c.inReg[slices.Index(c.inReg, v)] = name
			return
		}
		v = c.shiftCopy(v)
	}
	if i := slices.Index(c.inReg, name); i >= 0 {
		c.inReg[i] = ""
	}
	delete(c.slots, name)
	delete(c.inputs, name)
	r := c.use(v)
	c.drop(v)
	c.inReg[r], c.dirty[r] = name, true
}

func (c *compiler) shiftCopy(v string) string { return c.op(token.OR, v, v) }

func (c *compiler) addConsts(d *ast.GenDecl) {
	if d.Tok != token.CONST {
		return
	}
	for _, s := range d.Specs {
		v := s.(*ast.ValueSpec)
		for i, name := range v.Names {
			if i < len(v.Values) {
				if n, ok := c.constant(v.Values[i]); ok {
					c.consts[name.Name] = n
				}
			}
		}
	}
}

// transform is one to compile.
type transform struct {
	name       string // of the kernel
	file, from string
	n          int // numbers it transforms
}

var transforms = []transform{
	{"vp9DCT4", "../../vp9/itx_gen.go", "idct4", 4},
	{"vp9DCT8", "../../vp9/itx_gen.go", "idct8", 8},
	{"vp9DCT16", "../../vp9/itx_gen.go", "idct16", 16},
	{"vp9DCT32", "../../vp9/itx_gen.go", "idct32", 32},
	{"vp9ADST4", "../../vp9/transform.go", "iadst4", 4},
	{"vp9ADST8", "../../vp9/itx_gen.go", "iadst8", 8},
	{"vp9ADST16", "../../vp9/itx_gen.go", "iadst16", 16},
	{"mpeg2Rows", "../mpegdct/mpegdct.go", "idctRow", 8},
	{"mpeg2Columns", "../mpegdct/mpegdct.go", "idctColumn", 8},
	{"theoraRows", "../../theora/transform.go", "idctRow", 8},
	{"theoraColumns", "../../theora/transform.go", "idctColumn", 8},
}

func newCompiler(arm bool, n int) *compiler {
	c := &compiler{out: new(strings.Builder), consts: map[string]int64{}, slots: map[string]int{}, inputs: map[string]int{}, stride: 4 * n}
	c.target = target{arm, min(8, n), 16}
	if arm {
		c.target = target{arm, 4, 32}
	}
	c.inReg, c.used, c.dirty = make([]string, c.regs), make([]int, c.regs), make([]bool, c.regs)
	return c
}

// source reads the constants of a file and returns the statements of one of
// its functions.
func (c *compiler) source(path, name string) (list []ast.Stmt) {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		panic(err)
	}
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.GenDecl:
			c.addConsts(d)
		case *ast.FuncDecl:
			if d.Name.Name == name {
				list = flatten(d.Body.List)
			}
		}
	}
	if list == nil {
		panic("no function " + name)
	}
	return list
}

func (c *compiler) body(list []ast.Stmt) {
	for i, s := range list {
		c.stmt(s)
		c.forget(list[i+1:])
	}
}

// compile writes the vector version of a transform.
func compile(out *strings.Builder, arm bool, t transform) {
	c := newCompiler(arm, t.n)
	c.body(c.source(t.file, t.from))
	name, frame := t.name+"AVX2", 4*c.lanes*c.frame
	if arm {
		name = t.name + "NEON"
		if frame > 0 {
			frame += 16
		}
	}
	fmt.Fprintf(out, "// func %s(dst, src *int32)\nTEXT ·%s(SB), $%d-16\n", name, name, frame)
	if arm {
		out.WriteString("\tMOVD dst+0(FP), R0\n\tMOVD src+8(FP), R1\n")
		if frame > 0 {
			out.WriteString("\tMOVD $16(RSP), R2\n")
		}
		out.WriteString(c.out.String() + "\tRET\n\n")
		return
	}
	out.WriteString("\tMOVQ dst+0(FP), DI\n\tMOVQ src+8(FP), SI\n" + c.out.String() + "\tVZEROUPPER\n\tRET\n\n")
}

// zip interleaves the lower or upper halves of two values.
func (c *compiler) zip(amd, arm string, a, b string) string {
	x := c.use(a)
	y := c.use(b, x)
	name := c.temp()
	d := c.alloc(name, x, y)
	c.dirty[d] = true
	if c.arm {
		op, kind, _ := strings.Cut(arm, " ")
		c.line("@ %s v%d.%s, v%d.%s, v%d.%s", op, d, kind, x, kind, y, kind)
	} else {
		c.line("%s %s, %s, %s", amd, c.reg(y), c.reg(x), c.reg(d))
	}
	return name
}

// exchange exchanges the rows and columns of "out0" to "out3", which become
// name0 to name3.
func (c *compiler) exchange(name string) {
	var half [4]string
	for i := range half {
		a, b := fmt.Sprintf("out%d", i&^1), fmt.Sprintf("out%d", i|1)
		if i&1 == 0 {
			half[i] = c.zip("VPUNPCKLDQ", "zip1 4s", a, b)
		} else {
			half[i] = c.zip("VPUNPCKHDQ", "zip2 4s", a, b)
		}
	}
	var out [4]string
	for i := range out {
		if i&1 == 0 {
			out[i] = c.zip("VPUNPCKLQDQ", "trn1 2d", half[i>>1], half[i>>1|2])
		} else {
			out[i] = c.zip("VPUNPCKHQDQ", "trn2 2d", half[i>>1], half[i>>1|2])
		}
	}
	for i, v := range out {
		c.drop(half[i])
		c.inReg[slices.Index(c.inReg, fmt.Sprintf("out%d", i))] = ""
		c.assign(fmt.Sprintf("%s%d", name, i), v)
	}
}

// compileVP8 writes the whole of what a block of VP8 needs: its transform is
// so small that calls would take longer.
func compileVP8(out *strings.Builder, arm bool) {
	c := newCompiler(arm, 4)
	c.keep = true
	list := c.source("../../vp8/recon.go", "idct4")
	name := "vp8ResidualAVX2"
	if arm {
		name = "vp8ResidualNEON"
	}
	fmt.Fprintf(out, "// func %s(dst *uint16, ds int, coefs *int16)\nTEXT ·%s(SB), NOSPLIT, $0-24\n", name, name)
	if arm {
		out.WriteString("\tMOVD dst+0(FP), R0\n\tMOVD ds+8(FP), R4\n\tMOVD coefs+16(FP), R1\n")
	} else {
		out.WriteString("\tMOVQ dst+0(FP), DI\n\tMOVQ ds+8(FP), R8\n\tMOVQ coefs+16(FP), SI\n")
	}
	for i := range 4 {
		r := c.alloc(fmt.Sprintf("in%d", i))
		c.dirty[r] = true
		if arm {
			c.line("@ ldr d%d, [x1, #%d]", r, 8*i)
			c.line("@ sxtl v%d.4s, v%d.4h", r, r)
		} else {
			c.line("VPMOVSXWD %d(SI), X%d", 8*i, r)
		}
	}
	c.body(list)
	c.exchange("in")
	c.body(list)
	c.exchange("row")
	for i := range 4 {
		v := c.shift(false, c.op(token.ADD, fmt.Sprintf("row%d", i), "#4"), 3)
		r := c.use(v)
		d := c.alloc("d", r)
		if arm {
			c.line("@ ldr d%d, [x0]", d)
			c.line("@ sqxtn v%d.4h, v%d.4s", r, r)
			c.line("@ sqadd v%d.8h, v%d.8h, v%d.8h", r, r, d)
			c.line("@ sqxtun v%d.8b, v%d.8h", r, r)
			c.line("@ uxtl v%d.8h, v%d.8b", r, r)
			c.line("@ str d%d, [x0]", r)
			c.line("ADD R4, R0")
		} else {
			c.line("VPACKSSDW X%d, X%d, X%d", r, r, r)
			c.line("VMOVQ (DI), X%d", d)
			c.line("VPADDSW X%d, X%d, X%d", d, r, r)
			c.line("VPACKUSWB X%d, X%d, X%d", r, r, r)
			c.line("VPMOVZXBW X%d, X%d", r, r)
			c.line("VMOVQ X%d, (DI)", r)
			c.line("ADDQ R8, DI")
		}
		c.drop(v)
		c.inReg[d] = ""
	}
	if c.frame > 0 {
		panic("too few registers")
	}
	out.WriteString(c.out.String() + "\tRET\n\n")
}

// writeTransforms writes both files.
func writeTransforms() {
	const head = "// Code generated by gen_transforms.go. DO NOT EDIT.\n\n//go:build !purego\n\n#include \"textflag.h\"\n\n"
	var amd, arm strings.Builder
	for _, t := range transforms {
		compile(&amd, false, t)
		compile(&arm, true, t)
	}
	compileVP8(&amd, false)
	compileVP8(&arm, true)
	around(&amd, &arm)
	var data strings.Builder
	for i, v := range constants {
		n, _ := strconv.ParseInt(v, 10, 64)
		fmt.Fprintf(&data, "DATA const<>+%d(SB)/4, $%#x // %s\n", 4*i, uint32(n), v)
	}
	fmt.Fprintf(&data, "GLOBL const<>(SB), RODATA|NOPTR, $%d\n\n", 4*len(constants))
	text := strings.TrimSuffix(head+data.String()+amd.String(), "\n")
	if err := os.WriteFile(out("transforms_amd64.s"), []byte(text), 0o666); err != nil {
		panic(err)
	}
	writeNEON("transforms_arm64.s", strings.TrimSuffix(head+arm.String(), "\n"))
}

// around writes what goes with the transforms: turning rows into columns, and
// adding the result to samples.
func around(amd, arm *strings.Builder) {
	amd.WriteString(`// func transpose8AVX2(dst, src *int32, stride int)
TEXT ·transpose8AVX2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ stride+16(FP), R8
	LEAQ (R8)(R8*2), R9
	LEAQ (SI)(R8*4), R10
	LEAQ (DI)(R8*4), R11
	VMOVDQU (SI), Y0
	VMOVDQU (SI)(R8*1), Y1
	VMOVDQU (SI)(R8*2), Y2
	VMOVDQU (SI)(R9*1), Y3
	VMOVDQU (R10), Y4
	VMOVDQU (R10)(R8*1), Y5
	VMOVDQU (R10)(R8*2), Y6
	VMOVDQU (R10)(R9*1), Y7
	VPUNPCKLDQ Y1, Y0, Y8
	VPUNPCKHDQ Y1, Y0, Y9
	VPUNPCKLDQ Y3, Y2, Y10
	VPUNPCKHDQ Y3, Y2, Y11
	VPUNPCKLDQ Y5, Y4, Y12
	VPUNPCKHDQ Y5, Y4, Y13
	VPUNPCKLDQ Y7, Y6, Y14
	VPUNPCKHDQ Y7, Y6, Y15
	VPUNPCKLQDQ Y10, Y8, Y0
	VPUNPCKHQDQ Y10, Y8, Y1
	VPUNPCKLQDQ Y11, Y9, Y2
	VPUNPCKHQDQ Y11, Y9, Y3
	VPUNPCKLQDQ Y14, Y12, Y4
	VPUNPCKHQDQ Y14, Y12, Y5
	VPUNPCKLQDQ Y15, Y13, Y6
	VPUNPCKHQDQ Y15, Y13, Y7
	VPERM2I128 $0x20, Y4, Y0, Y8
	VPERM2I128 $0x20, Y5, Y1, Y9
	VPERM2I128 $0x20, Y6, Y2, Y10
	VPERM2I128 $0x20, Y7, Y3, Y11
	VPERM2I128 $0x31, Y4, Y0, Y12
	VPERM2I128 $0x31, Y5, Y1, Y13
	VPERM2I128 $0x31, Y6, Y2, Y14
	VPERM2I128 $0x31, Y7, Y3, Y15
	VMOVDQU Y8, (DI)
	VMOVDQU Y9, (DI)(R8*1)
	VMOVDQU Y10, (DI)(R8*2)
	VMOVDQU Y11, (DI)(R9*1)
	VMOVDQU Y12, (R11)
	VMOVDQU Y13, (R11)(R8*1)
	VMOVDQU Y14, (R11)(R8*2)
	VMOVDQU Y15, (R11)(R9*1)
	VZEROUPPER
	RET

// func transpose4AVX2(dst, src *int32, stride int)
TEXT ·transpose4AVX2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ stride+16(FP), R8
	LEAQ (R8)(R8*2), R9
	VMOVDQU (SI), X0
	VMOVDQU (SI)(R8*1), X1
	VMOVDQU (SI)(R8*2), X2
	VMOVDQU (SI)(R9*1), X3
	VPUNPCKLDQ X1, X0, X4
	VPUNPCKHDQ X1, X0, X5
	VPUNPCKLDQ X3, X2, X6
	VPUNPCKHDQ X3, X2, X7
	VPUNPCKLQDQ X6, X4, X0
	VPUNPCKHQDQ X6, X4, X1
	VPUNPCKLQDQ X7, X5, X2
	VPUNPCKHQDQ X7, X5, X3
	VMOVDQU X0, (DI)
	VMOVDQU X1, (DI)(R8*1)
	VMOVDQU X2, (DI)(R8*2)
	VMOVDQU X3, (DI)(R9*1)
	RET

// func addSamplesAVX2(dst *uint16, ds int, src *int32, n, rnd, shift, hi int)
TEXT ·addSamplesAVX2(SB), NOSPLIT, $0-56
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), R8
	MOVQ src+16(FP), SI
	MOVQ n+24(FP), R9
	MOVQ rnd+32(FP), AX
	VMOVD AX, X12
	VPBROADCASTD X12, Y12
	MOVQ shift+40(FP), AX
	VMOVD AX, X13
	MOVQ hi+48(FP), AX
	VMOVD AX, X15
	VPBROADCASTW X15, X15
	VPXOR X14, X14, X14
	MOVQ R9, R10
	CMPQ R9, $8
	JLT add4
add8:
	XORQ CX, CX
add8col:
	VPADDD (SI), Y12, Y0
	VPSRAD X13, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPACKSSDW X1, X0, X0
	VPADDSW (DI)(CX*2), X0, X0
	VPMAXSW X14, X0, X0
	VPMINSW X15, X0, X0
	VMOVDQU X0, (DI)(CX*2)
	ADDQ $32, SI
	ADDQ $8, CX
	CMPQ CX, R9
	JLT add8col
	ADDQ R8, DI
	DECQ R10
	JNZ add8
	VZEROUPPER
	RET
add4:
	VPADDD (SI), X12, X0
	VPSRAD X13, X0, X0
	VPACKSSDW X0, X0, X0
	VMOVQ (DI), X1
	VPADDSW X1, X0, X0
	VPMAXSW X14, X0, X0
	VPMINSW X15, X0, X0
	VMOVQ X0, (DI)
	ADDQ $16, SI
	ADDQ R8, DI
	DECQ R10
	JNZ add4
	VZEROUPPER
	RET

// func addBytesAVX2(dst *byte, ds int, src *int32)
TEXT ·addBytesAVX2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), R8
	MOVQ src+16(FP), SI
	MOVQ $8, CX
addrow:
	VMOVDQU (SI), X0
	VPACKSSDW 16(SI), X0, X0
	VPMOVZXBW (DI), X1
	VPADDSW X1, X0, X0
	VPACKUSWB X0, X0, X0
	VMOVQ X0, (DI)
	ADDQ $32, SI
	ADDQ R8, DI
	DECQ CX
	JNZ addrow
	RET

// func putBytesAVX2(dst *byte, ds int, src *int32)
TEXT ·putBytesAVX2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), R8
	MOVQ src+16(FP), SI
	MOVQ $8, CX
putrow:
	VMOVDQU (SI), X0
	VPACKSSDW 16(SI), X0, X0
	VPACKUSWB X0, X0, X0
	VMOVQ X0, (DI)
	ADDQ $32, SI
	ADDQ R8, DI
	DECQ CX
	JNZ putrow
	RET

`)
	arm.WriteString(`// func transpose4NEON(dst, src *int32, stride int)
TEXT ·transpose4NEON(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD stride+16(FP), R2
	@ ldr q0, [x1]
	ADD R2, R1
	@ ldr q1, [x1]
	ADD R2, R1
	@ ldr q2, [x1]
	ADD R2, R1
	@ ldr q3, [x1]
	@ trn1 v4.4s, v0.4s, v1.4s
	@ trn2 v5.4s, v0.4s, v1.4s
	@ trn1 v6.4s, v2.4s, v3.4s
	@ trn2 v7.4s, v2.4s, v3.4s
	@ trn1 v0.2d, v4.2d, v6.2d
	@ trn1 v1.2d, v5.2d, v7.2d
	@ trn2 v2.2d, v4.2d, v6.2d
	@ trn2 v3.2d, v5.2d, v7.2d
	@ str q0, [x0]
	ADD R2, R0
	@ str q1, [x0]
	ADD R2, R0
	@ str q2, [x0]
	ADD R2, R0
	@ str q3, [x0]
	RET

// func addSamplesNEON(dst *uint16, ds int, src *int32, n, rnd, shift, hi int)
TEXT ·addSamplesNEON(SB), NOSPLIT, $0-56
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD n+24(FP), R4
	MOVD rnd+32(FP), R7
	@ dup v14.4s, w7
	MOVD shift+40(FP), R7
	NEG R7, R7
	@ dup v13.4s, w7
	@ eor v12.16b, v12.16b, v12.16b
	MOVD hi+48(FP), R7
	@ dup v11.8h, w7
	MOVD R4, R5
row:
	MOVD R0, R8
	MOVD R4, R9
column:
	@ ldr q0, [x2]
	ADD $16, R2
	@ add v0.4s, v0.4s, v14.4s
	@ sshl v0.4s, v0.4s, v13.4s
	@ sqxtn v0.4h, v0.4s
	@ ldr d1, [x8]
	@ sqadd v0.8h, v0.8h, v1.8h
	@ smax v0.8h, v0.8h, v12.8h
	@ smin v0.8h, v0.8h, v11.8h
	@ str d0, [x8]
	ADD $8, R8
	SUBS $4, R9
	BNE column
	ADD R1, R0
	SUBS $1, R5
	BNE row
	RET

// func addBytesNEON(dst *byte, ds int, src *int32)
TEXT ·addBytesNEON(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD $8, R3
addrow:
	@ ldr q0, [x2]
	@ ldr q1, [x2, #16]
	ADD $32, R2
	@ sqxtn v0.4h, v0.4s
	@ sqxtn2 v0.8h, v1.4s
	@ ldr d1, [x0]
	@ uxtl v1.8h, v1.8b
	@ sqadd v0.8h, v0.8h, v1.8h
	@ sqxtun v0.8b, v0.8h
	@ str d0, [x0]
	ADD R1, R0
	SUBS $1, R3
	BNE addrow
	RET

// func putBytesNEON(dst *byte, ds int, src *int32)
TEXT ·putBytesNEON(SB), NOSPLIT, $0-24
	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD $8, R3
putrow:
	@ ldr q0, [x2]
	@ ldr q1, [x2, #16]
	ADD $32, R2
	@ sqxtn v0.4h, v0.4s
	@ sqxtn2 v0.8h, v1.4s
	@ sqxtun v0.8b, v0.8h
	@ str d0, [x0]
	ADD R1, R0
	SUBS $1, R3
	BNE putrow
	RET

`)
}
