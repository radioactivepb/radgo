//go:build ignore

// This program writes kernels_arm64.s. Go's assembler lacks most of the NEON
// instructions that the kernels need, so those are encoded here. In the text
// below they are the lines that start with an @, in the usual ARM syntax.
package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// The instructions by name and the arrangement of the result. Operands go
// to Rd, Rn and Rm in their order.
var encodings = map[string]uint32{
	"add 4s": 0x4ea08400, "add 8h": 0x4e608400, "sub 8h": 0x6e608400,
	"mul 8h": 0x4e609c00, "smull 4s": 0x0e60c000, "smull2 4s": 0x4e60c000,
	"smlal 4s": 0x0e608000, "smlal2 4s": 0x4e608000,
	"sshl 4s": 0x4ea04400, "ushl 8h": 0x6e604400,
	"sqxtn 4h": 0x0e614800, "sqxtn2 8h": 0x4e614800,
	"xtn 8b": 0x0e212800, "xtn2 16b": 0x4e212800,
	"smax 8h": 0x4e606400, "smin 8h": 0x4e606c00, "umin 8h": 0x6e606c00,
	"uqsub 8h": 0x6e602c00, "abs 8h": 0x4e60b800, "eor 16b": 0x6e201c00,
	"dup 4s": 0x4e040c00, "dup 8h": 0x4e020c00,
}

var (
	operand = regexp.MustCompile(`^[vqdwx](\d+)(?:\.(\w+))?(?:\[(\d)\])?$`)
	memory  = regexp.MustCompile(`^(ldr|str) ([qd])(\d+), \[x(\d+)(?:, (?:#(\d+)|x(\d+)))?\]$`)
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
		if m[1] == "ldr" {
			enc |= 0x00400000
		}
		enc |= number(m[4])<<5 | number(m[3])
		switch {
		case m[5] != "":
			enc |= number(m[5]) / size << 10
		case m[6] != "":
			if m[1] != "ldr" || m[2] != "q" {
				panic(line)
			}
			enc = 0x3ce06800 | number(m[6])<<16 | number(m[4])<<5 | number(m[3])
		}
		return enc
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
	case name == "sshr" && arrangement == "8h":
		return enc | 0x4f000400 | (32-imm)<<16
	case index >= 0:
		i := uint32(index)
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

const filterArgs = `	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD src+16(FP), R2
	MOVD ss+24(FP), R3
	MOVD w+32(FP), R4
	MOVD h+40(FP), R5
	MOVD f+48(FP), R6
	@ ldr q15, [x6]
	MOVW rnd+56(FP), R7
	@ dup v14.4s, w7
	MOVW shift+60(FP), R7
	NEG R7, R7
	@ dup v13.4s, w7
	MOVW lo+64(FP), R7
	@ dup v12.8h, w7
	MOVW hi+68(FP), R7
	@ dup v11.8h, w7
`

// finish turns the sums in v16 and v17 into samples in v16.
const finish = `	@ add v16.4s, v16.4s, v14.4s
	@ add v17.4s, v17.4s, v14.4s
	@ sshl v16.4s, v16.4s, v13.4s
	@ sshl v17.4s, v17.4s, v13.4s
	@ sqxtn v16.4h, v16.4s
	@ sqxtn2 v16.8h, v17.4s
	@ smax v16.8h, v16.8h, v12.8h
	@ smin v16.8h, v16.8h, v11.8h
`

// store writes v16 to the row at x8, 8 samples or the last 4, and goes on
// at label while there are more in the row.
func store(label string) string {
	return `	CMP $4, R9
	BEQ ` + label + `half
	@ str q16, [x8]
	ADD $16, R8
	SUBS $8, R9
	BNE ` + label + `
	B ` + label + `end
` + label + `half:
	@ str d16, [x8]
` + label + `end:
`
}

func source() string {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	p("// func filterHNEON(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, rnd, shift, lo, hi int32)\n")
	p("TEXT ·filterHNEON(SB), NOSPLIT, $0-72\n%s", filterArgs)
	p("hrow:\n\tMOVD R0, R8\n\tMOVD R4, R9\n\tMOVD R2, R10\nhcol:\n")
	p("\t@ ldr q0, [x10]\n\t@ ldr q1, [x10, #16]\n\tADD $16, R10\n")
	p("\t@ smull v16.4s, v0.4h, v15.h[0]\n\t@ smull2 v17.4s, v0.8h, v15.h[0]\n")
	for k := 1; k < 8; k++ {
		p("\t@ ext v2.16b, v0.16b, v1.16b, #%d\n", 2*k)
		p("\t@ smlal v16.4s, v2.4h, v15.h[%d]\n\t@ smlal2 v17.4s, v2.8h, v15.h[%d]\n", k, k)
	}
	p("%s%s", finish, store("hcol"))
	p("\tADD R1, R0\n\tADD R3, R2\n\tSUBS $1, R5\n\tBNE hrow\n\tRET\n\n")

	p("// func filterVNEON(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, rnd, shift, lo, hi int32)\n")
	p("TEXT ·filterVNEON(SB), NOSPLIT, $0-72\n%s", filterArgs)
	p("vrow:\n\tMOVD R0, R8\n\tMOVD R4, R9\n\tMOVD R2, R10\nvcol:\n\tMOVD R10, R11\n\tADD $16, R10\n")
	for k := 0; k < 8; k++ {
		op := "smlal"
		if k == 0 {
			op = "smull"
		}
		p("\t@ ldr q0, [x11]\n\tADD R3, R11\n")
		p("\t@ %s v16.4s, v0.4h, v15.h[%d]\n\t@ %s2 v17.4s, v0.8h, v15.h[%d]\n", op, k, op, k)
	}
	p("%s%s", finish, store("vcol"))
	p("\tADD R1, R0\n\tADD R3, R2\n\tSUBS $1, R5\n\tBNE vrow\n\tRET\n\n")

	const inputs = `	MOVD dst+0(FP), R0
	MOVD ds+8(FP), R1
	MOVD a+16(FP), R2
	MOVD as+24(FP), R3
	MOVD b+32(FP), R6
	MOVD bs+40(FP), R12
`
	const constants = `	MOVW rnd+%d(FP), R7
	@ dup v14.4s, w7
	MOVW shift+%d(FP), R7
	NEG R7, R7
	@ dup v13.4s, w7
	@ eor v12.16b, v12.16b, v12.16b
	MOVW hi+%d(FP), R7
	@ dup v11.8h, w7
`
	p("// func weighNEON(dst *uint16, ds int, a *uint16, as int, b *uint16, bs, w, h int, w01 uint32, rnd, shift, hi int32)\n")
	p("TEXT ·weighNEON(SB), NOSPLIT, $0-80\n%s\tMOVD w+48(FP), R4\n\tMOVD h+56(FP), R5\n", inputs)
	p("\tMOVWU w01+64(FP), R7\n\t@ dup v15.4s, w7\n"+constants, 68, 72, 76)
	p("wrow:\n\tMOVD R0, R8\n\tMOVD R4, R9\n\tMOVD R2, R10\n\tMOVD R6, R11\nwcol:\n")
	p("\tCMP $4, R9\n\tBEQ wload\n\t@ ldr q0, [x10]\n\t@ ldr q1, [x11]\n\tB wdo\nwload:\n\t@ ldr d0, [x10]\n\t@ ldr d1, [x11]\nwdo:\n")
	p("\tADD $16, R10\n\tADD $16, R11\n")
	p("\t@ smull v16.4s, v0.4h, v15.h[0]\n\t@ smull2 v17.4s, v0.8h, v15.h[0]\n")
	p("\t@ smlal v16.4s, v1.4h, v15.h[1]\n\t@ smlal2 v17.4s, v1.8h, v15.h[1]\n")
	p("%s%s", finish, store("wcol"))
	p("\tADD R1, R0\n\tADD R3, R2\n\tADD R12, R6\n\tSUBS $1, R5\n\tBNE wrow\n\tRET\n\n")

	p("// func blendNEON(dst *uint16, ds int, a *uint16, as int, b *uint16, bs int, m *uint16, ms, w, h int, rnd, shift, hi int32)\n")
	p("TEXT ·blendNEON(SB), NOSPLIT, $0-92\n%s\tMOVD m+48(FP), R13\n\tMOVD ms+56(FP), R14\n\tMOVD w+64(FP), R4\n\tMOVD h+72(FP), R5\n", inputs)
	p("\tMOVD $64, R7\n\t@ dup v15.8h, w7\n"+constants, 80, 84, 88)
	p("brow:\n\tMOVD R0, R8\n\tMOVD R4, R9\n\tMOVD R2, R10\n\tMOVD R6, R11\n\tMOVD R13, R15\nbcol:\n")
	p("\tCMP $4, R9\n\tBEQ bload\n\t@ ldr q0, [x10]\n\t@ ldr q1, [x11]\n\t@ ldr q2, [x15]\n\tB bdo\nbload:\n\t@ ldr d0, [x10]\n\t@ ldr d1, [x11]\n\t@ ldr d2, [x15]\nbdo:\n")
	p("\tADD $16, R10\n\tADD $16, R11\n\tADD $16, R15\n")
	p("\t@ sub v3.8h, v15.8h, v2.8h\n")
	p("\t@ smull v16.4s, v0.4h, v2.4h\n\t@ smull2 v17.4s, v0.8h, v2.8h\n")
	p("\t@ smlal v16.4s, v1.4h, v3.4h\n\t@ smlal2 v17.4s, v1.8h, v3.8h\n")
	p("%s%s", finish, store("bcol"))
	p("\tADD R1, R0\n\tADD R3, R2\n\tADD R12, R6\n\tADD R14, R13\n\tSUBS $1, R5\n\tBNE brow\n\tRET\n\n")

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
	return b.String()
}

func main() {
	var out strings.Builder
	out.WriteString("// Code generated by gen_neon.go. DO NOT EDIT.\n\n//go:build !purego\n\n#include \"textflag.h\"\n\n")
	for _, line := range strings.SplitAfter(source(), "\n") {
		if text, ok := strings.CutPrefix(line, "\t@ "); ok {
			text = strings.TrimSpace(text)
			line = fmt.Sprintf("\tWORD $0x%08x // %s\n", encode(text), text)
		}
		out.WriteString(line)
	}
	if err := os.WriteFile("kernels_arm64.s", []byte(out.String()), 0o666); err != nil {
		panic(err)
	}
}
