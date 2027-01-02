//go:build ignore

// This program is part of gen_neon.go. It has the kernels that are written
// only once, for AVX2 and NEON: vec is a small assembler with virtual
// registers, whose instructions both processors have, and gen_kernels.go and
// gen_itx16.go write with it.
//
// A vector has 16 words of 16 bits with AVX2 and 8 with NEON, or 8 and 4
// double words. Instructions that widen or narrow come in pairs, for the
// two halves of a vector as the processor likes to cut it.
package main

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
)

// v is a virtual vector register.
type v int

// g is a general register of the processor.
type g string

// vecOp is an instruction. In its text {d} is the register it sets, {a}, {b}
// and {c} those it reads. With keep it reads {d} as well.
type vecOp struct {
	text string
	d    v
	src  []v
	keep bool
}

const none v = -1

// value is what is known about a virtual register.
type value struct {
	memory   string // amd64: a constant, as an operand in memory
	constant string // how to make it again: a line of text with {d}
}

// vec writes one function for one processor.
type vec struct {
	arm    bool
	half   bool // amd64: with X registers, of 8 words
	name   string
	values []value
	ops    []vecOp
	free   []g
	regs   map[string]g
	labels int
	known  map[string]v
}

// constData is the data section of the amd64 file: constants of 32 bytes.
var constData []string

func constAddress(words string) string {
	i := slices.Index(constData, words)
	if i < 0 {
		i = len(constData)
		constData = append(constData, words)
	}
	return fmt.Sprintf("vec<>+%d(SB)", 32*i)
}

// words is the number of 16-bit words of a vector.
func (c *vec) words() int {
	if c.arm || c.half {
		return 8
	}
	return 16
}

func (c *vec) bytes() int { return 2 * c.words() }

func (c *vec) new() v {
	c.values = append(c.values, value{})
	return v(len(c.values) - 1)
}

func (c *vec) emit(text string, d v, src ...v) {
	c.ops = append(c.ops, vecOp{text: text, d: d, src: src})
}

// raw adds a line without vector registers.
func (c *vec) raw(format string, args ...any) { c.emit(fmt.Sprintf(format, args...), none) }

// pick chooses a line by processor. That of arm64 is for the encoder.
func (c *vec) pick(amd, arm string) string {
	if c.arm {
		return "@ " + arm
	}
	return amd
}

// Arguments and general registers.

// scratch is a register for short use in one instruction or two.
func (c *vec) scratch() string {
	if c.arm {
		return "R20"
	}
	return "AX"
}

func (c *vec) gp(name string) g {
	if len(c.free) == 0 {
		panic(c.name + ": out of general registers")
	}
	r := c.free[0]
	c.free = c.free[1:]
	c.regs[name] = r
	return r
}

// drop frees a general register.
func (c *vec) drop(r g) { c.free = append([]g{r}, c.free...) }

// arg loads an argument, which is at offset in the frame.
func (c *vec) arg(name string, offset int) g {
	r := c.gp(name)
	c.raw("%s %s+%d(FP), %s", c.mov(), name, offset, r)
	return r
}

func (c *vec) mov() string {
	if c.arm {
		return "MOVD"
	}
	return "MOVQ"
}

func (c *vec) addg(r g, n any) {
	if c.arm {
		c.raw("ADD %s, %s", operandText(n), r)
	} else {
		c.raw("ADDQ %s, %s", operandText(n), r)
	}
}

func (c *vec) subg(r g, n any) {
	if c.arm {
		c.raw("SUB %s, %s", operandText(n), r)
	} else {
		c.raw("SUBQ %s, %s", operandText(n), r)
	}
}

func operandText(n any) string {
	if i, ok := n.(int); ok {
		return fmt.Sprintf("$%d", i)
	}
	return string(n.(g))
}

func (c *vec) copyg(from g, name string) g {
	r := c.gp(name)
	c.raw("%s %s, %s", c.mov(), from, r)
	return r
}

func (c *vec) setg(r g, n any) { c.raw("%s %s, %s", c.mov(), operandText(n), r) }

func (c *vec) label() string {
	c.labels++
	return fmt.Sprintf("l%d", c.labels)
}

func (c *vec) place(label string) { c.raw("%s:", label) }

func (c *vec) jump(label string) {
	if c.arm {
		c.raw("B %s", label)
	} else {
		c.raw("JMP %s", label)
	}
}

// jumpLess jumps if r is less than n.
func (c *vec) jumpLess(r g, n any, label string) {
	if c.arm {
		c.raw("CMP %s, %s", operandText(n), r)
		c.raw("BLT %s", label)
	} else {
		c.raw("CMPQ %s, %s", r, operandText(n))
		c.raw("JLT %s", label)
	}
}

// loop repeats f while count, less step each time, is above zero.
func (c *vec) loop(count g, step int, f func()) {
	label := c.label()
	c.raw("loop %s:", label)
	f()
	if c.arm {
		c.raw("SUBS $%d, %s", step, count)
		c.raw("end BGT %s", label)
	} else {
		c.raw("SUBQ $%d, %s", step, count)
		c.raw("end JG %s", label)
	}
}

// Constants.

func (c *vec) constant(key, data, arm string) v {
	if x, ok := c.known[key]; ok {
		return x
	}
	x := c.new()
	c.known[key] = x
	if c.arm {
		c.values[x].constant = arm
	} else {
		c.values[x].memory = constAddress(data)
	}
	return x
}

// k16 has n in every word.
func (c *vec) k16(n int) v {
	w := uint16(n)
	return c.constant(fmt.Sprintf("w%d", w), repeat(uint64(w)*0x0001000100010001),
		fmt.Sprintf("MOVD $%d, R20\n\t@ dup {d}.8h, w20", w))
}

// k32 has n in every double word.
func (c *vec) k32(n int) v {
	w := uint32(n)
	return c.constant(fmt.Sprintf("d%d", w), repeat(uint64(w)*0x0000000100000001),
		fmt.Sprintf("MOVD $%d, R20\n\t@ dup {d}.4s, w20", w))
}

func repeat(q uint64) string {
	return fmt.Sprintf("%#x %#x %#x %#x", q, q, q, q)
}

// k16s has words of its own in each lane of 8.
func (c *vec) k16s(w [8]int) v {
	var q [2]uint64
	for i, n := range w {
		q[i/4] |= uint64(uint16(n)) << (16 * (i % 4))
	}
	return c.k64(q)
}

// k8s has bytes of its own in each lane of 16.
func (c *vec) k8s(b [16]int) v {
	var q [2]uint64
	for i, n := range b {
		q[i/8] |= uint64(uint8(n)) << (8 * (i % 8))
	}
	return c.k64(q)
}

func (c *vec) k32s(d [4]int) v {
	return c.k64([2]uint64{uint64(uint32(d[0])) | uint64(uint32(d[1]))<<32, uint64(uint32(d[2])) | uint64(uint32(d[3]))<<32})
}

func (c *vec) k64(q [2]uint64) v {
	return c.constant(fmt.Sprintf("q%x", q), fmt.Sprintf("%#x %#x %#x %#x", q[0], q[1], q[0], q[1]),
		fmt.Sprintf("MOVD $%#x, R20\n\tMOVD $%#x, R21\n\t@ fmov d{d#}, x20\n\t@ ins {d}.d[1], x21", q[0], q[1]))
}

// zero has no bit set.
func (c *vec) zero() v {
	if x, ok := c.known["zero"]; ok {
		return x
	}
	x := c.new()
	c.known["zero"] = x
	c.values[x].constant = c.pick("VPXOR {d}, {d}, {d}", "eor {d}.16b, {d}.16b, {d}.16b")
	return x
}

// op adds an instruction with a result.
func (c *vec) op(amd, arm string, src ...v) v {
	d := c.new()
	c.emit(c.pick(amd, arm), d, src...)
	return d
}

// two is an instruction of two operands. The second may be in memory.
func (c *vec) two(amd, arm, arrangement string, a, b v) v {
	return c.op(amd+" {b}, {a}, {d}", fmt.Sprintf("%s {d}.%s, {a}.%s, {b}.%s", arm, arrangement, arrangement, arrangement), a, b)
}

func (c *vec) add16(a, b v) v  { return c.two("VPADDW", "add", "8h", a, b) }
func (c *vec) sub16(a, b v) v  { return c.two("VPSUBW", "sub", "8h", a, b) }
func (c *vec) adds16(a, b v) v { return c.two("VPADDSW", "sqadd", "8h", a, b) }
func (c *vec) addu16(a, b v) v { return c.two("VPADDUSW", "uqadd", "8h", a, b) } // unsigned, saturating
func (c *vec) subu16(a, b v) v { return c.two("VPSUBUSW", "uqsub", "8h", a, b) } // unsigned, saturating
func (c *vec) max16(a, b v) v  { return c.two("VPMAXSW", "smax", "8h", a, b) }
func (c *vec) min16(a, b v) v  { return c.two("VPMINSW", "smin", "8h", a, b) }
func (c *vec) mul16(a, b v) v  { return c.two("VPMULLW", "mul", "8h", a, b) }
func (c *vec) gt16(a, b v) v   { return c.two("VPCMPGTW", "cmgt", "8h", a, b) }
func (c *vec) add32(a, b v) v  { return c.two("VPADDD", "add", "4s", a, b) }
func (c *vec) sub32(a, b v) v  { return c.two("VPSUBD", "sub", "4s", a, b) }
func (c *vec) mul32(a, b v) v  { return c.two("VPMULLD", "mul", "4s", a, b) }
func (c *vec) max32(a, b v) v  { return c.two("VPMAXSD", "smax", "4s", a, b) }
func (c *vec) min32(a, b v) v  { return c.two("VPMINSD", "smin", "4s", a, b) }
func (c *vec) minu32(a, b v) v { return c.two("VPMINUD", "umin", "4s", a, b) }
func (c *vec) and(a, b v) v    { return c.two("VPAND", "and", "16b", a, b) }
func (c *vec) or(a, b v) v     { return c.two("VPOR", "orr", "16b", a, b) }
func (c *vec) xor(a, b v) v    { return c.two("VPXOR", "eor", "16b", a, b) }

// eq32 compares double words.
func (c *vec) eq32(a, b v) v { return c.two("VPCMPEQD", "cmeq", "4s", a, b) }

// not(a) and b.
func (c *vec) andnot(a, b v) v {
	return c.op("VPANDN {b}, {a}, {d}", "bic {d}.16b, {b}.16b, {a}.16b", a, b)
}

func (c *vec) float(a v) v    { return c.op("VCVTDQ2PS {a}, {d}", "ucvtf {d}.4s, {a}.4s", a) }
func (c *vec) truncate(a v) v { return c.op("VCVTTPS2DQ {a}, {d}", "fcvtzu {d}.4s, {a}.4s", a) }
func (c *vec) divide(a, b v) v {
	return c.two("VDIVPS", "fdiv", "4s", a, b)
}

// small32 is mul32 of numbers that have 16 bits with their sign, of which at
// least one is not negative.
func (c *vec) small32(a, b v) v { return c.two("VPMADDWD", "mul", "4s", a, b) }

// mulr16 is (a*b + 1<<14) >> 15.
func (c *vec) mulr16(a, b v) v { return c.two("VPMULHRSW", "sqrdmulh", "8h", a, b) }

func (c *vec) abs16(a v) v { return c.op("VPABSW {a}, {d}", "abs {d}.8h, {a}.8h", a) }

func (c *vec) shift(amd, arm, arrangement string, a v, n int) v {
	if n == 0 {
		return a
	}
	return c.op(fmt.Sprintf("%s $%d, {a}, {d}", amd, n), fmt.Sprintf("%s {d}.%s, {a}.%s, #%d", arm, arrangement, arrangement, n), a)
}

func (c *vec) shl16(a v, n int) v { return c.shift("VPSLLW", "shl", "8h", a, n) }
func (c *vec) sra16(a v, n int) v { return c.shift("VPSRAW", "sshr", "8h", a, n) }
func (c *vec) srl16(a v, n int) v { return c.shift("VPSRLW", "ushr", "8h", a, n) }
func (c *vec) shl32(a v, n int) v { return c.shift("VPSLLD", "shl", "4s", a, n) }
func (c *vec) sra32(a v, n int) v { return c.shift("VPSRAD", "sshr", "4s", a, n) }
func (c *vec) srl32(a v, n int) v { return c.shift("VPSRLD", "ushr", "4s", a, n) }

// count is a shift count that isn't a constant, for shiftRight and shiftLeft:
// of words or double words.
func (c *vec) count(name string, offset int, right bool, wide bool) v {
	d := c.new()
	if !c.arm {
		c.raw("MOVQ %s+%d(FP), AX", name, offset)
		c.emit("VMOVQ AX, {d:x}", d)
		return d
	}
	c.raw("MOVD %s+%d(FP), R20", name, offset)
	if right {
		c.raw("NEG R20, R20")
	}
	if wide {
		c.emit("@ dup {d}.4s, w20", d)
	} else {
		c.emit("@ dup {d}.8h, w20", d)
	}
	return d
}

func (c *vec) srlBy16(a, n v) v {
	return c.op("VPSRLW {b:x}, {a}, {d}", "ushl {d}.8h, {a}.8h, {b}.8h", a, n)
}
func (c *vec) shlBy16(a, n v) v {
	return c.op("VPSLLW {b:x}, {a}, {d}", "ushl {d}.8h, {a}.8h, {b}.8h", a, n)
}
func (c *vec) srlBy32(a, n v) v {
	return c.op("VPSRLD {b:x}, {a}, {d}", "ushl {d}.4s, {a}.4s, {b}.4s", a, n)
}
func (c *vec) sraBy32(a, n v) v {
	return c.op("VPSRAD {b:x}, {a}, {d}", "sshl {d}.4s, {a}.4s, {b}.4s", a, n)
}

// spread16 and spread32 have an argument in every word or double word.
func (c *vec) spread16(name string, offset int) v {
	d := c.new()
	c.raw("%s %s+%d(FP), %s", c.mov(), name, offset, c.scratch())
	c.toAll16(d)
	return d
}

func (c *vec) toAll16(d v) {
	if c.arm {
		c.emit("@ dup {d}.8h, w20", d)
		return
	}
	c.emit("VMOVD AX, {d:x}", d)
	c.ops = append(c.ops, vecOp{text: "VPBROADCASTW {d:x}, {d}", d: d, keep: true})
}

func (c *vec) spread32(name string, offset int) v {
	d := c.new()
	c.raw("%s %s+%d(FP), %s", c.mov(), name, offset, c.scratch())
	if c.arm {
		c.emit("@ dup {d}.4s, w20", d)
		return d
	}
	c.emit("VMOVD AX, {d:x}", d)
	c.ops = append(c.ops, vecOp{text: "VPBROADCASTD {d:x}, {d}", d: d, keep: true})
	return d
}

// Memory. Offsets are in bytes.

func (c *vec) load(p g, offset int) v {
	d := c.new()
	c.loadTo(d, p, offset)
	return d
}

func (c *vec) loadTo(d v, p g, offset int) {
	c.emit(c.pick(fmt.Sprintf("VMOVDQU %d(%s), {d}", offset, p), fmt.Sprintf("ldr q{d#}, [%s, #%d]", lower(p), offset)), d)
	if c.arm && (offset < 0 || offset&15 != 0) {
		c.ops[len(c.ops)-1].text = fmt.Sprintf("@ ldur q{d#}, [%s, #%d]", lower(p), offset)
	}
}

// part loads only n bytes, which keeps clear of what was just written beside
// them.
func (c *vec) part(p g, offset, n int) v {
	if n == c.bytes() {
		return c.load(p, offset)
	}
	d := c.new()
	switch {
	case c.arm:
		c.emit(fmt.Sprintf("@ ldr d{d#}, [%s, #%d]", lower(p), offset), d)
	case n == 16:
		c.emit(fmt.Sprintf("VMOVDQU %d(%s), {d:x}", offset, p), d)
	default:
		c.emit(fmt.Sprintf("VMOVQ %d(%s), {d:x}", offset, p), d)
	}
	return d
}

func lower(p g) string { return "x" + strings.TrimPrefix(string(p), "R") }

// loadRow loads a vector, or on amd64 with two rows of 8 words at once: one
// at p and one at p plus stride.
func (c *vec) loadRow(p g, offset int, two bool, stride g) v {
	if !two || c.arm {
		return c.load(p, offset)
	}
	d := c.new()
	c.emit(fmt.Sprintf("VMOVDQU %d(%s), {d:x}", offset, p), d)
	c.ops = append(c.ops, vecOp{text: fmt.Sprintf("VINSERTI128 $1, %d(%s)(%s*1), {d}, {d}", offset, p, stride), d: d, keep: true})
	return d
}

// rows loads n bytes of a row of samples, and no more. With two it has the next
// row after them.
func (c *vec) rows(s samples, n int, two bool) v {
	if n == c.bytes() {
		return c.load(s.p, 0)
	}
	d := c.new()
	if c.arm {
		c.emit(fmt.Sprintf("@ ldr %s{d#}, [%s]", map[int]string{8: "d", 4: "s"}[n], lower(s.p)), d)
		return d
	}
	next := fmt.Sprintf("(%s)(%s*1)", s.p, s.stride)
	switch n {
	case 16:
		c.emit(fmt.Sprintf("VMOVDQU (%s), {d:x}", s.p), d)
		next = fmt.Sprintf("VINSERTI128 $1, %s, {d}, {d}", next)
	case 8:
		c.emit(fmt.Sprintf("VMOVQ (%s), {d:x}", s.p), d)
		next = fmt.Sprintf("VMOVHPS %s, {d:x}, {d:x}", next)
	case 4:
		c.emit(fmt.Sprintf("VMOVD (%s), {d:x}", s.p), d)
		next = fmt.Sprintf("VPINSRD $1, %s, {d:x}, {d:x}", next)
	}
	if two {
		c.ops = append(c.ops, vecOp{text: next, d: d, keep: true})
	}
	return d
}

// storeRows is the reverse of rows.
func (c *vec) storeRows(x v, s samples, n int, two bool) {
	c.store(x, s.p, 0, n)
	if !two {
		return
	}
	next := fmt.Sprintf("(%s)(%s*1)", s.p, s.stride)
	switch n {
	case 16:
		c.emit("VEXTRACTI128 $1, {a}, "+next, none, x)
	case 8:
		c.emit("VMOVHPS {a:x}, "+next, none, x)
	case 4:
		c.emit("VPEXTRD $1, {a:x}, "+next, none, x)
	}
}

// all16 has the word at an address in every word.
func (c *vec) all16(p g, offset int) v {
	d := c.new()
	if c.arm {
		c.raw("MOVHU %d(%s), R20", offset, p)
		c.emit("@ dup {d}.8h, w20", d)
	} else {
		c.emit(fmt.Sprintf("VPBROADCASTW %d(%s), {d}", offset, p), d)
	}
	return d
}

// all32 has the double word at an address in every one.
func (c *vec) all32(p g, offset int) v {
	d := c.new()
	if c.arm {
		c.raw("MOVWU %d(%s), R20", offset, p)
		c.emit("@ dup {d}.4s, w20", d)
	} else {
		c.emit(fmt.Sprintf("VPBROADCASTD %d(%s), {d}", offset, p), d)
	}
	return d
}

// wide loads half a vector of unsigned words as double words.
func (c *vec) wide(p g, offset int) v {
	d := c.new()
	if c.arm {
		if offset < 0 || offset&7 != 0 {
			c.emit(fmt.Sprintf("@ ldur d{d#}, [%s, #%d]", lower(p), offset), d)
		} else {
			c.emit(fmt.Sprintf("@ ldr d{d#}, [%s, #%d]", lower(p), offset), d)
		}
		c.ops = append(c.ops, vecOp{text: "@ uxtl {d}.4s, {d}.4h", d: d, keep: true})
		return d
	}
	c.emit(fmt.Sprintf("VPMOVZXWD %d(%s), {d}", offset, p), d)
	return d
}

// store writes n bytes: a vector, or the first 16 or 8 of it.
func (c *vec) store(x v, p g, offset, n int) {
	switch {
	case c.arm && n == 16:
		c.emit(fmt.Sprintf("@ str q{a#}, [%s, #%d]", lower(p), offset), none, x)
	case c.arm && n == 4:
		c.emit(fmt.Sprintf("@ str s{a#}, [%s, #%d]", lower(p), offset), none, x)
	case c.arm:
		c.emit(fmt.Sprintf("@ str d{a#}, [%s, #%d]", lower(p), offset), none, x)
	case n == 32:
		c.emit(fmt.Sprintf("VMOVDQU {a}, %d(%s)", offset, p), none, x)
	case n == 16:
		c.emit(fmt.Sprintf("VMOVDQU {a:x}, %d(%s)", offset, p), none, x)
	case n == 4:
		c.emit(fmt.Sprintf("VMOVD {a:x}, %d(%s)", offset, p), none, x)
	default:
		c.emit(fmt.Sprintf("VMOVQ {a:x}, %d(%s)", offset, p), none, x)
	}
}

// Pairs: the halves of a vector with wider numbers.

type pair [2]v

func (c *vec) both(x, y pair, f func(a, b v) v) pair { return pair{f(x[0], y[0]), f(x[1], y[1])} }
func (c *vec) each(x pair, f func(a v) v) pair       { return pair{f(x[0]), f(x[1])} }

// zip interleaves words for dot.
func (c *vec) zip(a, b v) pair {
	return pair{
		c.op("VPUNPCKLWD {b}, {a}, {d}", "zip1 {d}.8h, {a}.8h, {b}.8h", a, b),
		c.op("VPUNPCKHWD {b}, {a}, {d}", "zip2 {d}.8h, {a}.8h, {b}.8h", a, b),
	}
}

// dot is the sum of products of signed words as double words: a*ka + b*kb
// for two vectors and their factors.
func (c *vec) dot(a, ka, b, kb v) pair {
	if !c.arm {
		x, k := c.zip(a, b), c.zip(ka, kb)
		return c.both(x, k, func(a, b v) v { return c.op("VPMADDWD {b}, {a}, {d}", "", a, b) })
	}
	return c.dotAdd(pair{
		c.op("", "smull {d}.4s, {a}.4h, {b}.4h", a, ka),
		c.op("", "smull2 {d}.4s, {a}.8h, {b}.8h", a, ka),
	}, b, kb)
}

// dotAdd adds b*kb to a sum that dot made and nothing else uses, on arm64.
func (c *vec) dotAdd(s pair, b, kb v) pair {
	c.ops = append(c.ops,
		vecOp{text: "@ smlal {d}.4s, {a}.4h, {b}.4h", d: s[0], src: []v{b, kb}, keep: true},
		vecOp{text: "@ smlal2 {d}.4s, {a}.8h, {b}.8h", d: s[1], src: []v{b, kb}, keep: true})
	return s
}

// dotConst is dot for factors that are constants: a*ka + b*kb.
func (c *vec) dotConst(a v, ka int, b v, kb int) pair {
	if c.arm {
		return c.dot(a, c.k16(ka), b, c.k16(kb))
	}
	k := c.pairs(ka, kb)
	return c.each(c.zip(a, b), func(a v) v { return c.op("VPMADDWD {b}, {a}, {d}", "", a, k) })
}

// pairs is the constant with a and b in every other word.
func (c *vec) pairs(a, b int) v { return c.k32(int(uint32(uint16(a)) | uint32(uint16(b))<<16)) }

// narrow puts a pair into words, signed and saturated, or unsigned.
func (c *vec) narrow(x pair) v {
	if !c.arm {
		return c.op("VPACKSSDW {b}, {a}, {d}", "", x[0], x[1])
	}
	d := c.op("", "sqxtn {d}.4h, {a}.4s", x[0])
	c.ops = append(c.ops, vecOp{text: "@ sqxtn2 {d}.8h, {a}.4s", d: d, src: []v{x[1]}, keep: true})
	return d
}

func (c *vec) narrowu(x pair) v {
	if !c.arm {
		return c.op("VPACKUSDW {b}, {a}, {d}", "", x[0], x[1])
	}
	d := c.op("", "sqxtun {d}.4h, {a}.4s", x[0])
	c.ops = append(c.ops, vecOp{text: "@ sqxtun2 {d}.8h, {a}.4s", d: d, src: []v{x[1]}, keep: true})
	return d
}

// round is narrow((x + 1<<(n-1)) >> n).
func (c *vec) round(x pair, n int) v {
	if !c.arm {
		rnd := c.k32(1 << (n - 1))
		return c.narrow(c.each(x, func(a v) v { return c.sra32(c.add32(a, rnd), n) }))
	}
	d := c.op("", fmt.Sprintf("sqrshrn {d}.4h, {a}.4s, #%d", n), x[0])
	c.ops = append(c.ops, vecOp{text: fmt.Sprintf("@ sqrshrn2 {d}.8h, {a}.4s, #%d", n), d: d, src: []v{x[1]}, keep: true})
	return d
}

// ordered stores 8 double words, of which each half of the vector has a part,
// as words: unlike narrow, x[0] has the first.
func (c *vec) ordered(x pair) v {
	d := c.narrowu(x)
	if c.arm {
		return d
	}
	return c.op("VPERMQ $0xd8, {a}, {d}", "", d)
}

// set gives x, which was set before, another value.
func (c *vec) set(x, a v) { c.emit(c.pick("VMOVDQA {a}, {d}", "orr {d}.16b, {a}.16b, {a}.16b"), x, a) }

// Register allocation.

// text writes the function: its registers, and the stack if those run out,
// which is allowed only outside loops.
func (c *vec) text(args string, size int) string {
	const never = math.MaxInt
	n := 16
	if c.arm {
		n = 32
	}
	// Where each value is read. A value that a loop uses, but that was set
	// before it, is in use until its end.
	uses := make([][]int, len(c.values))
	first := make([]int, len(c.values))
	for i := range first {
		first[i] = never
	}
	type span struct{ from, to int }
	var loops []span
	var open []int
	for i, o := range c.ops {
		if strings.HasPrefix(o.text, "loop ") {
			open = append(open, i)
		}
		if strings.HasPrefix(o.text, "end ") {
			loops = append(loops, span{open[len(open)-1], i})
			open = open[:len(open)-1]
		}
		for _, s := range o.src {
			uses[s] = append(uses[s], i)
			if c.values[s].constant != "" {
				first[s] = min(first[s], i)
			}
		}
		if o.d != none {
			if first[o.d] != never && !o.keep {
				uses[o.d] = append(uses[o.d], i) // set again
			}
			if o.keep {
				uses[o.d] = append(uses[o.d], i)
			}
			first[o.d] = min(first[o.d], i)
		}
	}
	// Constants that are used in a loop are made before the outermost one.
	before := map[int][]v{}
	for x := range c.values {
		if c.values[x].constant == "" || len(uses[x]) == 0 {
			continue
		}
		at := first[x]
		for again := true; again; {
			again = false
			for _, l := range loops {
				if l.from < at && at <= l.to {
					at, again = l.from, true
				}
			}
		}
		if at != first[x] {
			first[x] = at
			before[at] = append(before[at], v(x))
		}
	}
	for again := true; again; {
		again = false
		for _, l := range loops {
			for x := range uses {
				if first[x] > l.from || len(uses[x]) == 0 {
					continue
				}
				if last := uses[x][len(uses[x])-1]; last > l.from && last < l.to {
					uses[x] = append(uses[x], l.to)
					again = true
				}
			}
		}
	}
	nextUse := func(x v, after int) int {
		i, _ := slices.BinarySearch(uses[x], after)
		if i == len(uses[x]) {
			return never
		}
		return uses[x][i]
	}
	var out strings.Builder
	line := func(s string) { out.WriteString("\t" + s + "\n") }
	holds := make([]v, n)
	dirty := make([]bool, n)
	for i := range holds {
		holds[i] = none
	}
	slots := map[v]int{}
	var freeSlots []int
	frame := 0
	where := func(x v) int { return slices.Index(holds, x) }
	slotText := func(i int) string {
		if c.arm {
			return fmt.Sprintf("[x19, #%d]", 16*i)
		}
		return fmt.Sprintf("%d(SP)", c.bytes()*i)
	}
	reg := func(i int, kind string) string {
		switch {
		case kind == "#":
			return fmt.Sprint(i)
		case c.arm:
			return fmt.Sprintf("v%d", i)
		case kind == ":x" || c.half:
			return fmt.Sprintf("X%d", i)
		}
		return fmt.Sprintf("Y%d", i)
	}
	replace := func(s, name string, i int) string {
		for _, kind := range []string{"", "#", ":x"} {
			s = strings.ReplaceAll(s, "{"+name+kind+"}", reg(i, kind))
		}
		return s
	}
	depth := 0
	// A branch that ends the function, from fork to join, leaves what is
	// where as it was.
	type state struct {
		holds     []v
		dirty     []bool
		slots     map[v]int
		freeSlots []int
	}
	var forks []state
	// take returns a register for a value at instruction i, without those
	// that are pinned.
	take := func(i int, pinned []int) int {
		best, far := -1, -1
		for r, x := range holds {
			if slices.Contains(pinned, r) {
				continue
			}
			if x == none {
				return r
			}
			next := nextUse(x, i)
			if next == never {
				return r
			}
			if next > far {
				best, far = r, next
			}
		}
		x := holds[best]
		if depth > 0 {
			panic(c.name + ": out of vector registers in a loop")
		}
		if c.values[x].constant == "" && dirty[best] {
			s, ok := slots[x]
			if !ok {
				if k := len(freeSlots); k > 0 {
					s, freeSlots = freeSlots[k-1], freeSlots[:k-1]
				} else {
					s = frame
					frame++
				}
				slots[x] = s
			}
			if c.arm {
				line(fmt.Sprintf("@ str q%d, %s", best, slotText(s)))
			} else {
				line(fmt.Sprintf("VMOVDQU %s, %s", reg(best, ""), slotText(s)))
			}
		}
		return best
	}
	bring := func(x v, i int, pinned []int) int {
		if r := where(x); r >= 0 {
			return r
		}
		r := take(i, pinned)
		holds[r], dirty[r] = x, false
		if t := c.values[x].constant; t != "" {
			line(replace(t, "d", r))
			return r
		}
		s, ok := slots[x]
		if !ok {
			panic(fmt.Sprintf("%s: value %d is not set at %q", c.name, x, c.ops[i].text))
		}
		if c.arm {
			line(fmt.Sprintf("@ ldr q%d, %s", r, slotText(s)))
		} else {
			line(fmt.Sprintf("VMOVDQU %s, %s", slotText(s), reg(r, "")))
		}
		return r
	}
	for i, o := range c.ops {
		for _, x := range before[i] {
			bring(x, i, nil)
		}
		// Free what is not needed any more.
		for r, x := range holds {
			if x != none && nextUse(x, i) == never {
				holds[r] = none
			}
		}
		for x, s := range slots {
			if nextUse(x, i) == never {
				freeSlots = append(freeSlots, s)
				delete(slots, x)
			}
		}
		slices.Sort(freeSlots)
		text := o.text
		if s, ok := strings.CutPrefix(text, "loop "); ok {
			depth++
			out.WriteString(s + "\n")
			continue
		}
		if text == "fork" {
			forks = append(forks, state{slices.Clone(holds), slices.Clone(dirty), maps.Clone(slots), slices.Clone(freeSlots)})
			continue
		}
		if text == "join" {
			s := forks[len(forks)-1]
			forks = forks[:len(forks)-1]
			holds, dirty, slots, freeSlots = s.holds, s.dirty, s.slots, s.freeSlots
			continue
		}
		if s, ok := strings.CutPrefix(text, "end "); ok {
			depth--
			line(s)
			continue
		}
		if strings.HasSuffix(text, ":") {
			out.WriteString(strings.TrimPrefix(text, "inner ") + "\n")
			continue
		}
		var pinned []int
		for k, x := range o.src {
			name := string(rune('a' + k))
			if m := c.values[x].memory; m != "" {
				if strings.Contains(text, " {"+name+"}, ") && !strings.Contains(text, "("+"{"+name) && k == len(o.src)-1 && strings.HasPrefix(strings.SplitN(text, " ", 2)[1], "{"+name+"}") {
					text = strings.ReplaceAll(text, "{"+name+"}", m)
					continue
				}
				// Not where memory may be: through a register.
				r := where(x)
				if r < 0 {
					r = take(i, pinned)
					holds[r], dirty[r] = x, false
					line(fmt.Sprintf("VMOVDQU %s, %s", m, reg(r, "")))
				}
				text = replace(text, name, r)
				pinned = append(pinned, r)
				continue
			}
			r := bring(x, i, pinned)
			pinned = append(pinned, r)
			text = replace(text, name, r)
		}
		if o.d != none {
			r := where(o.d)
			if o.keep && r < 0 {
				r = bring(o.d, i, pinned)
			}
			if r < 0 {
				// A source that is read here for the last time may give its
				// register: each line is one instruction.
				for k, x := range o.src {
					if c.values[x].memory == "" && c.values[x].constant == "" && nextUse(x, i+1) == never && where(x) >= 0 && k < len(o.src) {
						r = where(x)
						break
					}
				}
			}
			if r < 0 {
				r = take(i, pinned)
			}
			holds[r], dirty[r] = o.d, true
			text = replace(text, "d", r)
		}
		line(text)
	}
	flag := "NOSPLIT, "
	bytes := 0
	if frame > 0 {
		flag = ""
		bytes = frame * c.bytes()
		if c.arm {
			bytes += 16
		}
	}
	suffix := "AVX2"
	head := ""
	if c.arm {
		suffix = "NEON"
		if frame > 0 {
			head = "\tMOVD $16(RSP), R19\n"
		}
	}
	return fmt.Sprintf("// func %s%s(%s)\nTEXT ·%s%s(SB), %s$%d-%d\n%s%s\n", c.name, suffix, args, c.name, suffix, flag, bytes, size, head, out.String())
}

// ret ends the function.
func (c *vec) ret() {
	if !c.arm && !c.half {
		c.raw("VZEROUPPER")
	}
	c.raw("RET")
}

func newVec(name string, arm bool) *vec {
	c := &vec{name: name, arm: arm, regs: map[string]g{}, known: map[string]v{}}
	if arm {
		c.free = []g{"R0", "R1", "R2", "R3", "R4", "R5", "R6", "R7", "R8", "R9", "R10", "R11", "R12", "R13", "R14", "R15", "R22", "R23", "R24", "R25"}
	} else {
		c.free = []g{"DI", "SI", "DX", "CX", "R8", "R9", "R10", "R11", "R12", "R13", "BX"}
	}
	return c
}

// define writes a kernel for both processors. args is its Go signature; all
// arguments have 8 bytes.
func define(amd, arm *strings.Builder, name, args string, f func(c *vec)) {
	size := 8 * (strings.Count(args, ",") + 1)
	for _, isArm := range []bool{false, true} {
		c := newVec(name, isArm)
		f(c)
		out := amd
		if isArm {
			out = arm
		}
		out.WriteString(c.text(args, size))
	}
	declared = append(declared, [2]string{name, args})
}

// declared are the kernels, for their declarations in Go.
var declared [][2]string
