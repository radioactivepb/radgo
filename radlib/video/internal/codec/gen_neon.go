//go:build ignore

// This program writes kernels_arm64.s and, with gen_draw.go and
// gen_transforms.go, the other generated files. Go's assembler lacks most of
// the NEON instructions that the kernels need, so those are encoded here. In
// the text below they are the lines that start with an @, in the usual ARM
// syntax.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The instructions by name and the arrangement of the result. Operands go
// to Rd, Rn and Rm in their order.
var encodings = map[string]uint32{
	"sub 4s": 0x6ea08400, "mul 4s": 0x4ea09c00,
	"add 4s": 0x4ea08400, "addp 4s": 0x4ea0bc00, "add 8h": 0x4e608400, "sub 8h": 0x6e608400,
	"mul 8h": 0x4e609c00, "smull 4s": 0x0e60c000, "smull2 4s": 0x4e60c000,
	"smlal 4s": 0x0e608000, "smlal2 4s": 0x4e608000,
	"sshl 4s": 0x4ea04400, "ushl 8h": 0x6e604400,
	"zip1 4s": 0x4e803800, "zip2 4s": 0x4e807800, "sxtl 4s": 0x0f10a400,
	"sqadd 8h": 0x4e600c00, "sqxtun 8b": 0x2e212800, "uxtl 8h": 0x2f08a400,
	"sqxtn 4h": 0x0e614800, "sqxtn2 8h": 0x4e614800,
	"xtn 8b": 0x0e212800, "xtn2 16b": 0x4e212800,
	"smax 8h": 0x4e606400, "smin 8h": 0x4e606c00, "umin 8h": 0x6e606c00,
	"uqsub 8h": 0x6e602c00, "abs 8h": 0x4e60b800, "eor 16b": 0x6e201c00,
	"uabd 8h": 0x6e607400, "umax 8h": 0x6e606400, "cmgt 8h": 0x4e603400,
	"and 16b": 0x4e201c00, "bic 16b": 0x4e601c00, "orr 16b": 0x4ea01c00, "bit 16b": 0x6ea01c00,
	"trn1 8h": 0x4e402800, "trn2 8h": 0x4e406800, "trn1 4s": 0x4e802800, "trn2 4s": 0x4e806800,
	"trn1 2d": 0x4ec02800, "trn2 2d": 0x4ec06800,
	"uqadd 8h": 0x6e600c00, "smax 4s": 0x4ea06400, "smin 4s": 0x4ea06c00, "umin 4s": 0x6ea06c00,
	"cmeq 4s": 0x6ea08c00, "cmge 8h": 0x4e603c00, "sqrdmulh 8h": 0x6e60b400,
	"zip1 8h": 0x4e403800, "zip2 8h": 0x4e407800, "addp 8h": 0x4e60bc00,
	"bsl 16b": 0x6e601c00, "rev64 8h": 0x4e600800,
	"fdiv 4s": 0x6e20fc00, "fcvtzu 4s": 0x6ea1b800,
	"ins d": 0x4e181c00, "fmov ": 0x9e670000,
	"umull 4s": 0x2e60c000, "umull2 4s": 0x6e60c000, "umlal 4s": 0x2e608000, "umlal2 4s": 0x6e608000,
	"umlsl 4s": 0x2e60a000, "umlsl2 4s": 0x6e60a000,
	"umull 8h": 0x2e20c000, "umull2 8h": 0x6e20c000, "umlal 8h": 0x2e208000, "umlal2 8h": 0x6e208000,
	"umlsl 8h": 0x2e20a000, "umlsl2 8h": 0x6e20a000,
	"smull 2d": 0x0ea0c000, "smull2 2d": 0x4ea0c000, "smlal 2d": 0x0ea08000, "smlal2 2d": 0x4ea08000,
	"add 2d": 0x4ee08400, "mla 4s": 0x4ea09400, "ushl 4s": 0x6ea04400, "uzp2 4s": 0x4e805800,
	"fmul 4s": 0x6e20dc00, "fadd 4s": 0x4e20d400, "fsub 4s": 0x4ea0d400, "fmax 4s": 0x4e20f400, "fmin 4s": 0x4ea0f400,
	"fsqrt 4s": 0x6ea1f800, "fcvtzs 4s": 0x4ea1b800, "scvtf 4s": 0x4e21d800, "ucvtf 4s": 0x6e21d800,
	"uzp1 4s":   0x4e801800,
	"sqxtun 4h": 0x2e612800, "sqxtun2 8h": 0x6e612800, "tbl 16b": 0x4e000000,
	"uxtl 4s": 0x2f10a400, "uxtl2 4s": 0x6f10a400,
	"dup 4s": 0x4e040c00, "dup 8h": 0x4e020c00, "dup 16b": 0x4e010c00,
}

var (
	operand = regexp.MustCompile(`^[vqdwx](\d+)(?:\.(\w+))?(?:\[(\d)\])?$`)
	near    = regexp.MustCompile(`^(ld|st)ur ([qd])(\d+), \[x(\d+), #(-?\d+)\]$`)
	memory  = regexp.MustCompile(`^(ldr|str) ([qds])(\d+), \[x(\d+)(?:, (?:#(\d+)|x(\d+)))?\]$`)
)

func number(s string) uint32 {
	n, err := strconv.Atoi(s)
	if err != nil {
		panic(err)
	}
	return uint32(n)
}

func encode(line string) uint32 {
	if m := memory.FindStringSubmatch(line); m != nil {
		enc, size := uint32(0x3d800000), uint32(16)
		if m[2] == "d" {
			enc, size = 0xfd000000, 8
		}
		if m[2] == "s" {
			enc, size = 0xbd000000, 4
		}
		if m[1] == "ldr" {
			enc |= 0x00400000
		}
		enc |= number(m[4])<<5 | number(m[3])
		switch {
		case m[5] != "":
			if number(m[5])%size != 0 || number(m[5])/size > 4095 {
				panic(line)
			}
			enc |= number(m[5]) / size << 10
		case m[6] != "":
			if m[1] != "ldr" || m[2] != "q" {
				panic(line)
			}
			enc = 0x3ce06800 | number(m[6])<<16 | number(m[4])<<5 | number(m[3])
		}
		return enc
	}
	if m := near.FindStringSubmatch(line); m != nil {
		enc := uint32(0x3cc00000)
		if m[2] == "d" {
			enc = 0xfc400000
		}
		if m[1] == "st" {
			enc -= 0x00400000
		}
		offset, err := strconv.Atoi(m[5])
		if err != nil || offset < -256 || offset > 255 {
			panic(line)
		}
		return enc | uint32(offset&511)<<12 | number(m[4])<<5 | number(m[3])
	}
	if d, ok := strings.CutPrefix(line, "fmov x20, d"); ok {
		return 0x9e660000 | number(d)<<5 | 20
	}
	name, rest, _ := strings.Cut(line, " ")
	ops := strings.Split(rest, ", ")
	var regs []uint32
	arrangement, index, imm := "", -1, uint32(0)
	for i, op := range ops {
		if strings.HasPrefix(op, "#") {
			imm = number(op[1:])
			continue
		}
		m := operand.FindStringSubmatch(op)
		if m == nil {
			panic(line)
		}
		regs = append(regs, number(m[1]))
		if i == 0 {
			arrangement = m[2]
		}
		if m[3] != "" {
			index = int(number(m[3]))
		}
	}
	for len(regs) < 3 {
		regs = append(regs, 0)
	}
	enc := regs[2]<<16 | regs[1]<<5 | regs[0]
	switch {
	case name == "ext":
		return enc | 0x6e000000 | imm<<11
	case name == "sqshrn" && arrangement == "4h":
		return enc | 0x0f009400 | (32-imm)<<16
	case name == "sqshrn2" && arrangement == "8h":
		return enc | 0x4f009400 | (32-imm)<<16
	case name == "sshr" && arrangement == "8h":
		return enc | 0x4f000400 | (32-imm)<<16
	case name == "ushr" && arrangement == "8h":
		return enc | 0x6f000400 | (32-imm)<<16
	case name == "sshr" && arrangement == "4s":
		return enc | 0x4f000400 | (64-imm)<<16
	case name == "shl" && arrangement == "4s":
		return enc | 0x4f005400 | (32+imm)<<16
	case name == "shl" && arrangement == "8h":
		return enc | 0x4f005400 | (16+imm)<<16
	case name == "ushr" && arrangement == "4s":
		return enc | 0x6f000400 | (64-imm)<<16
	case name == "sqrshrn":
		return enc | 0x0f009c00 | (32-imm)<<16
	case name == "sqrshrn2":
		return enc | 0x4f009c00 | (32-imm)<<16
	case index >= 0 && name != "ins":
		i := uint32(index)
		if regs[2] > 15 {
			panic(line)
		}
		enc |= 0x0f400000 | i>>2<<11 | i>>1&1<<21 | i&1<<20
		switch strings.TrimSuffix(name, "2") {
		case "smull":
			enc |= 0xa000
		case "smlal":
			enc |= 0x2000
		default:
			panic(line)
		}
		if strings.HasSuffix(name, "2") {
			enc |= 1 << 30
		}
		return enc
	}
	base, ok := encodings[name+" "+arrangement]
	if !ok {
		panic("unknown instruction: " + line)
	}
	return base | enc
}

func source() string {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	// v0 samples, v1 largest, v2 smallest, v3 sum, v7 sum for a tap.
	offsets := []int{8, 9, 10, 11, 12, 13} // registers; the negative ones in 14 to 21 without 18
	negative := []int{14, 15, 16, 17, 19, 20}
	p("// func cdefNEON(dst *uint16, ds int, src *uint16, ss, w, h int, p *CdefParams)\n")
	p("TEXT ·cdefNEON(SB), NOSPLIT, $0-56\n")
	p("\tMOVD dst+0(FP), R0\n\tMOVD ds+8(FP), R1\n\tMOVD src+16(FP), R2\n\tMOVD ss+24(FP), R3\n\tMOVD w+32(FP), R4\n\tMOVD h+40(FP), R5\n\tMOVD p+48(FP), R6\n")
	p("\tMOVHU 0(R6), R21\n\t@ dup v20.8h, w21\n\tMOVHU 2(R6), R22\n\t@ dup v21.8h, w22\n")
	p("\tMOVHU 4(R6), R7\n\tNEG R7, R7\n\t@ dup v22.8h, w7\n\tMOVHU 6(R6), R7\n\tNEG R7, R7\n\t@ dup v23.8h, w7\n")
	p("\tMOVHU 8(R6), R7\n\t@ dup v24.8h, w7\n\tMOVHU 10(R6), R7\n\t@ dup v25.8h, w7\n\tMOVD $8, R7\n\t@ dup v26.8h, w7\n")
	for i := range offsets {
		p("\tMOVW %d(R6), R%d\n\tLSL $1, R%d\n\tNEG R%d, R%d\n", 12+4*i, offsets[i], offsets[i], offsets[i], negative[i])
	}
	pair := func(i, strength, shift int) {
		for _, r := range []int{offsets[i], negative[i]} {
			p("\t@ ldr q4, [x2, x%d]\n", r)
			p("\t@ smax v1.8h, v1.8h, v4.8h\n\t@ umin v2.8h, v2.8h, v4.8h\n\t@ sub v4.8h, v4.8h, v0.8h\n")
			p("\t@ abs v5.8h, v4.8h\n\t@ sshr v4.8h, v4.8h, #15\n\t@ ushl v6.8h, v5.8h, v%d.8h\n", shift)
			p("\t@ uqsub v6.8h, v%d.8h, v6.8h\n\t@ umin v6.8h, v6.8h, v5.8h\n", strength)
			p("\t@ eor v6.16b, v6.16b, v4.16b\n\t@ sub v6.8h, v6.8h, v4.8h\n\t@ add v7.8h, v7.8h, v6.8h\n")
		}
	}
	clear := func(v int) { p("\t@ eor v%d.16b, v%d.16b, v%d.16b\n", v, v, v) }
	p("crow:\n\t@ ldr q0, [x2]\n\t@ ldr q1, [x2]\n\t@ ldr q2, [x2]\n")
	clear(3)
	p("\tCBZ R21, csecond\n")
	for i := 0; i < 2; i++ {
		clear(7)
		pair(i, 20, 22)
		p("\t@ mul v7.8h, v7.8h, v%d.8h\n\t@ add v3.8h, v3.8h, v7.8h\n", 24+i)
	}
	p("csecond:\n\tCBZ R22, cfinish\n")
	clear(7)
	pair(2, 21, 23)
	pair(4, 21, 23)
	p("\t@ add v7.8h, v7.8h, v7.8h\n")
	pair(3, 21, 23)
	pair(5, 21, 23)
	p("\t@ add v3.8h, v3.8h, v7.8h\n")
	p("cfinish:\n\t@ sshr v4.8h, v3.8h, #15\n\t@ add v3.8h, v3.8h, v4.8h\n\t@ add v3.8h, v3.8h, v26.8h\n\t@ sshr v3.8h, v3.8h, #4\n")
	p("\t@ add v0.8h, v0.8h, v3.8h\n\t@ smax v0.8h, v0.8h, v2.8h\n\t@ smin v0.8h, v0.8h, v1.8h\n")
	p("\tCMP $4, R4\n\tBEQ cnarrow\n\t@ str q0, [x0]\n\tB cnext\ncnarrow:\n\t@ str d0, [x0]\ncnext:\n")
	p("\tADD R1, R0\n\tADD R3, R2\n\tSUBS $1, R5\n\tBNE crow\n\tRET\n\n")

	p("// func packBytesNEON(dst *byte, src *uint16, n int)\n")
	p("TEXT ·packBytesNEON(SB), NOSPLIT, $0-24\n\tMOVD dst+0(FP), R0\n\tMOVD src+8(FP), R1\n\tMOVD n+16(FP), R2\n")
	p("pack:\n\t@ ldr q0, [x1]\n\t@ ldr q1, [x1, #16]\n\t@ xtn v0.8b, v0.8h\n\t@ xtn2 v0.16b, v1.8h\n\t@ str q0, [x0]\n")
	p("\tADD $32, R1\n\tADD $16, R0\n\tSUBS $16, R2\n\tBNE pack\n\tRET\n")
	p("\n")
	warp(p)
	p("\n")
	deblock(p)
	return b.String()
}

// warp writes the two passes of AV1's warp filter.
func warp(p func(string, ...any)) {
	// dot8 leaves in v16 and v20 the sums of 8 outputs, each with its own
	// filter. The samples of output k are at x10+k*x11, its position is
	// w12+k*w13, and x6 is the filters.
	dot8 := func() {
		for k := range 8 {
			p("\tLSRW $10, R12, R14\n\tLSL $4, R14\n")
			p("\t@ ldr q0, [x10]\n\tADD R11, R10\n")
			p("\t@ ldr q1, [x6, x14]\n\tADDW R13, R12\n")
			p("\t@ smull v%d.4s, v0.4h, v1.4h\n\t@ smlal2 v%d.4s, v0.8h, v1.8h\n", 16+k, 16+k)
		}
		for _, v := range []int{16, 20} {
			p("\t@ addp v%d.4s, v%d.4s, v%d.4s\n", v, v, v+1)
			p("\t@ addp v%d.4s, v%d.4s, v%d.4s\n", v+2, v+2, v+3)
			p("\t@ addp v%d.4s, v%d.4s, v%d.4s\n", v, v, v+2)
		}
	}
	// words adds v14 to the sums, shifts them by v13 and makes them the words
	// of v16.
	words := func() {
		p("\t@ add v16.4s, v16.4s, v14.4s\n\t@ add v20.4s, v20.4s, v14.4s\n")
		p("\t@ sshl v16.4s, v16.4s, v13.4s\n\t@ sshl v20.4s, v20.4s, v13.4s\n")
		p("\t@ sqxtn v16.4h, v16.4s\n\t@ sqxtn2 v16.8h, v20.4s\n")
	}
	constants := func(rnd, shift int) {
		p("\tMOVW %d(R7), R15\n\t@ dup v14.4s, w15\n", rnd)
		p("\tMOVW %d(R7), R15\n\tNEG R15, R15\n\t@ dup v13.4s, w15\n", shift)
	}
	p("// func warpNEON(dst *uint16, ds int, src *uint16, ss int, p *WarpParams, tmp *[8][16]int16)\n")
	p("TEXT ·warpNEON(SB), NOSPLIT, $0-48\n")
	p("\tMOVD p+32(FP), R7\n\tMOVD 0(R7), R6\n")
	constants(32, 36)
	p("\tMOVD ss+24(FP), R11\n\tMOVD tmp+40(FP), R0\n\tMOVD src+16(FP), R2\n")
	p("\tMOVW 8(R7), R3\n\tMOVW 12(R7), R4\n\tMOVW 16(R7), R13\n") // X, Alpha, Beta
	p("\tMOVD $8, R5\nacross:\n")
	// Rows 0 to 7 of a column, then rows 7 to 14.
	p("\tMOVD R2, R10\n\tMOVW R3, R12\n")
	dot8()
	words()
	p("\t@ str q16, [x0]\n")
	p("\tSUB R11, R10\n\tSUBW R13, R12\n")
	dot8()
	words()
	p("\tADD $14, R0, R1\n\t@ str q16, [x1]\n")
	p("\tADD $32, R0\n\tADD $2, R2\n\tADDW R4, R3\n\tSUBS $1, R5\n\tBNE across\n")

	constants(40, 44)
	p("\tMOVW 48(R7), R15\n\t@ dup v12.8h, w15\n\tMOVW 52(R7), R15\n\t@ dup v11.8h, w15\n")
	p("\tMOVD $32, R11\n\tMOVD tmp+40(FP), R2\n\tMOVD dst+0(FP), R0\n\tMOVD ds+8(FP), R1\n")
	p("\tMOVW 20(R7), R3\n\tMOVW 24(R7), R13\n\tMOVW 28(R7), R4\n") // Y, Gamma, Delta
	p("\tMOVD $8, R5\ndown:\n\tMOVD R2, R10\n\tMOVW R3, R12\n")
	dot8()
	words()
	p("\t@ smax v16.8h, v16.8h, v12.8h\n\t@ smin v16.8h, v16.8h, v11.8h\n\t@ str q16, [x0]\n")
	p("\tADD R1, R0\n\tADD $2, R2\n\tADDW R4, R3\n\tSUBS $1, R5\n\tBNE down\n\tRET\n")
}

// deblock writes the deblocking filter and the transposition for its vertical
// edges.
func deblock(p func(string, ...any)) {
	// v4 to v11 are the samples p3 to p0 and q0 to q3 as they were, v16 to
	// v24 the numbers of DeblockLimits. v26 is what is filtered, v27 where
	// the variance is high.
	const p3, p2, p1, p0, q0, q1, q2, q3 = 4, 5, 6, 7, 8, 9, 10, 11
	const limit, blimit, thresh, _, lo, hi, top, three, four = 16, 17, 18, 19, 20, 21, 22, 23, 24
	h := func(name string, d, n, m int) { p("\t@ %s v%d.8h, v%d.8h, v%d.8h\n", name, d, n, m) }
	bits := func(name string, d, n, m int) { p("\t@ %s v%d.16b, v%d.16b, v%d.16b\n", name, d, n, m) }
	// most puts the largest of v[d] and the differences into v[d].
	most := func(d int, pairs ...[2]int) {
		for _, q := range pairs {
			h("uabd", 31, q[0], q[1])
			h("umax", d, d, 31)
		}
	}
	test := func(v int, reg string) { p("\t@ xtn v31.8b, v%d.8h\n\tVMOV V31.D[0], %s\n", v, reg) }

	p("// func deblockNEON(q0 *uint16, stride, size int, l *DeblockLimits) bool\n")
	p("TEXT ·deblockNEON(SB), NOSPLIT, $0-33\n")
	p("\tMOVD q0+0(FP), R0\n\tMOVD stride+8(FP), R1\n\tMOVD size+16(FP), R2\n\tMOVD l+24(FP), R3\n")
	for i := range 9 {
		p("\t@ ldr q%d, [x3, #%d]\n", limit+i, 16*i)
	}
	p("\tSUB R1<<2, R0, R4\n\tMOVD R4, R6\n")
	for v := p3; v <= q3; v++ {
		p("\t@ ldr q%d, [x6]\n\tADD R1, R6\n", v)
	}
	h("uabd", 30, p1, p0)
	most(30, [2]int{q1, q0})
	h("cmgt", 27, 30, thresh)
	most(30, [2]int{p2, p1}, [2]int{q2, q1})
	most(30, [2]int{p3, p2}, [2]int{q3, q2})
	h("cmgt", 26, 30, limit)
	h("uabd", 30, p0, q0)
	h("add", 30, 30, 30)
	h("uabd", 31, p1, q1)
	p("\t@ ushr v31.8h, v31.8h, #1\n")
	h("add", 30, 30, 31)
	h("cmgt", 30, 30, blimit)
	bits("orr", 30, 30, 26) // what isn't filtered
	test(30, "R7")
	p("\tCMN $1, R7\n\tBEQ dnone\n")
	p("\tMOVD $-1, R7\n\t@ dup v26.8h, w7\n")
	bits("eor", 26, 26, 30)
	p("\tCMP $6, R2\n\tBEQ douter\n")

	// The narrow filter, into v0 to v3, where the filter mask is zero without
	// effect.
	put := func(v int) { // clip a sample
		h("smax", v, v, 31)
		h("smin", v, v, top)
	}
	h("sub", 0, p1, q1)
	h("smax", 0, 0, lo)
	h("smin", 0, 0, hi)
	bits("and", 0, 0, 27)
	h("sub", 1, q0, p0)
	h("add", 0, 0, 1)
	h("add", 1, 1, 1)
	h("add", 0, 0, 1)
	h("smax", 0, 0, lo)
	h("smin", 0, 0, hi)
	bits("and", 0, 0, 26)
	h("add", 1, 0, three)
	h("add", 2, 0, four)
	h("smin", 1, 1, hi)
	h("smin", 2, 2, hi)
	p("\t@ sshr v1.8h, v1.8h, #3\n\t@ sshr v2.8h, v2.8h, #3\n")
	bits("eor", 31, 31, 31)
	h("add", 1, p0, 1) // p0
	put(1)
	p("\tMOVD $1, R7\n\t@ dup v3.8h, w7\n")
	h("add", 3, 3, 2)
	p("\t@ sshr v3.8h, v3.8h, #1\n")
	bits("bic", 3, 3, 27)
	h("sub", 2, q0, 2) // q0
	put(2)
	h("add", 0, p1, 3) // p1
	put(0)
	h("sub", 3, q1, 3) // q1
	put(3)

	// The samples to write: v26, v0 to v3, v27 are p2 to q2.
	bits("orr", 26, p2, p2)
	bits("orr", 27, q2, q2)

	p("dwrite:\n")
	for _, v := range []int{26, 0, 1, 2, 3, 27} {
		p("\tADD R1, R4\n\t@ str q%d, [x4]\n", v)
	}
	p("\tMOVD $1, R7\n\tMOVB R7, ret+32(FP)\n\tRET\n")

	// The filter of size 6: v0 is what of the difference the narrow filter
	// gets, v3 the rest.
	p("douter:\n")
	h("sub", 0, p1, q1)
	h("smax", 0, 0, lo)
	h("smin", 0, 0, hi)
	h("sub", 1, q0, p0)
	h("add", 0, 0, 1)
	h("add", 1, 1, 1)
	h("add", 0, 0, 1)
	h("smax", 0, 0, lo)
	h("smin", 0, 0, hi)
	bits("and", 0, 0, 26)
	bits("bic", 3, 0, 27)
	bits("and", 0, 0, 27)
	h("add", 1, 0, three)
	h("add", 2, 0, four)
	h("smin", 1, 1, hi)
	h("smin", 2, 2, hi)
	p("\t@ sshr v1.8h, v1.8h, #3\n\t@ sshr v2.8h, v2.8h, #3\n")
	p("\tMOVD $63, R7\n\t@ dup v30.8h, w7\n\t@ shl v0.8h, v3.8h, #3\n")
	h("add", 3, 3, 0)   // 9 times
	h("add", 26, 3, 3)  // 18 times
	h("add", 27, 26, 3) // 27 times
	for _, v := range []int{3, 26, 27} {
		h("add", v, v, 30)
		p("\t@ sshr v%d.8h, v%d.8h, #7\n", v, v)
	}
	bits("eor", 31, 31, 31)
	h("add", 1, 1, 27)
	h("add", 2, 2, 27)
	h("add", 1, p0, 1)
	h("sub", 2, q0, 2)
	h("add", 0, p1, 26)
	h("sub", 27, q2, 3)
	h("add", 28, p2, 3)
	h("sub", 3, q1, 26)
	bits("orr", 26, 28, 28)
	for _, v := range []int{26, 0, 1, 2, 3, 27} {
		put(v)
	}
	p("\tB dwrite\n")
	p("dnone:\n\tMOVB ZR, ret+32(FP)\n\tRET\n\n")

	p("// func transposeNEON(dst *uint16, ds int, src *uint16, ss int)\n")
	p("TEXT ·transposeNEON(SB), NOSPLIT, $0-32\n")
	p("\tMOVD dst+0(FP), R0\n\tMOVD ds+8(FP), R1\n\tMOVD src+16(FP), R2\n\tMOVD ss+24(FP), R3\n")
	for i := range 8 {
		p("\t@ ldr q%d, [x2]\n\tADD R3, R2\n", i)
	}
	// Each step exchanges halves of twice the size.
	from, to := 0, 16
	for _, s := range []struct {
		arrangement string
		apart       int
	}{{"8h", 1}, {"4s", 2}, {"2d", 4}} {
		for i := range 8 {
			if i&s.apart == 0 {
				for k, name := range []string{"trn1", "trn2"} {
					p("\t@ %s v%d.%s, v%d.%s, v%d.%s\n", name, to+i+k*s.apart, s.arrangement, from+i, s.arrangement, from+i+s.apart, s.arrangement)
				}
			}
		}
		from, to = to, from
	}
	for i := range 8 {
		p("\t@ str q%d, [x0]\n\tADD R1, R0\n", from+i)
	}
	p("\tRET\n")
}

// writeNEON writes a file with the lines that start with an @ encoded.
func writeNEON(name, source string) {
	var b strings.Builder
	for _, line := range strings.SplitAfter(source, "\n") {
		if text, ok := strings.CutPrefix(line, "\t@ "); ok {
			text = strings.TrimSpace(text)
			line = fmt.Sprintf("\tWORD $0x%08x // %s\n", encode(text), text)
		}
		b.WriteString(line)
	}
	if err := os.WriteFile(out(name), []byte(b.String()), 0o666); err != nil {
		panic(err)
	}
}

// out is where the files go: the first argument, or else this directory.
func out(name string) string {
	if len(os.Args) > 1 {
		return filepath.Join(os.Args[1], name)
	}
	return name
}

func main() {
	writeNEON("kernels_arm64.s", "// Code generated by gen_neon.go. DO NOT EDIT.\n\n//go:build !purego\n\n#include \"textflag.h\"\n\n"+source())
	writeNEON("draw_arm64.s", "// Code generated by gen_draw.go. DO NOT EDIT.\n\n//go:build !purego\n\n#include \"textflag.h\"\n\n"+draw())
	writeTransforms()
	writeVec()
}
