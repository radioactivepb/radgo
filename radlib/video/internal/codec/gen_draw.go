//go:build ignore

package main

import (
	"fmt"
	"strings"
)

// draw returns the functions of draw_vector.go for arm64. In gen_neon.go is how
// the lines that start with an @ are read.
func draw() string {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	p("// func scaleRow(dst *uint32, src *byte, p *pick, blocks int, words bool, round, shift uint32)\n")
	p("TEXT ·scaleRow(SB), NOSPLIT, $0-44\n")
	p("\tMOVD dst+0(FP), R0\n\tMOVD src+8(FP), R1\n\tMOVD p+16(FP), R2\n\tMOVD blocks+24(FP), R3\n")
	p("\tMOVW round+36(FP), R7\n\t@ dup v16.4s, w7\n")
	p("\tMOVW shift+40(FP), R7\n\tNEG R7, R7\n\t@ dup v17.4s, w7\n")
	p("loop:\n\tMOVWU 0(R2), R5\n\tMOVWU 4(R2), R6\n\tADD $8, R2\n")
	p("\t@ ldr q0, [x1, x5]\n\t@ ldr q1, [x1, x6]\n")
	p("\tVLD1.P 64(R2), [V2.B16, V3.B16, V4.B16, V5.B16]\n")
	for i := range 2 {
		p("\t@ tbl v%d.16b, v%d.16b, v%d.16b\n", i, i, 2+i)
		p("\t@ umull v6.4s, v%d.4h, v%d.4h\n\t@ umull2 v7.4s, v%d.8h, v%d.8h\n", i, 4+i, i, 4+i)
		p("\t@ addp v%d.4s, v6.4s, v7.4s\n", i)
		p("\t@ add v%d.4s, v%d.4s, v16.4s\n\t@ ushl v%d.4s, v%d.4s, v17.4s\n", i, i, i, i)
	}
	p("\tVST1.P [V0.B16, V1.B16], 32(R0)\n\tSUBS $1, R3\n\tBNE loop\n\tRET\n\n")

	for _, words := range []bool{false, true} {
		name, kind := "widenBytes", "byte"
		if words {
			name, kind = "widenWords", "uint16"
		}
		p("// func %s(dst *uint32, src *%s, blocks int, shift uint32)\nTEXT ·%s(SB), NOSPLIT, $0-28\n", name, kind, name)
		p("\tMOVD dst+0(FP), R0\n\tMOVD src+8(FP), R1\n\tMOVD blocks+16(FP), R3\n\tMOVW shift+24(FP), R7\n\t@ dup v17.4s, w7\nloop:\n")
		if words {
			p("\tVLD1.P 16(R1), [V2.B16]\n")
		} else {
			p("\tVLD1.P 8(R1), [V2.B8]\n\t@ uxtl v2.8h, v2.8b\n")
		}
		p("\t@ uxtl v0.4s, v2.4h\n\t@ uxtl2 v1.4s, v2.8h\n\t@ ushl v0.4s, v0.4s, v17.4s\n\t@ ushl v1.4s, v1.4s, v17.4s\n")
		p("\tVST1.P [V0.B16, V1.B16], 32(R0)\n\tSUBS $1, R3\n\tBNE loop\n\tRET\n\n")
	}

	for _, name := range []string{"mixRow", "addMixedRow"} {
		p("// func %s(dst, a, b *uint32, blocks int, v uint32)\nTEXT ·%s(SB), NOSPLIT, $0-36\n", name, name)
		p("\tMOVD dst+0(FP), R0\n\tMOVD a+8(FP), R1\n\tMOVD b+16(FP), R2\n\tMOVD blocks+24(FP), R3\n\tMOVW v+32(FP), R7\n\t@ dup v17.4s, w7\n")
		p("loop:\n\tVLD1.P 32(R1), [V0.B16, V1.B16]\n\tVLD1.P 32(R2), [V2.B16, V3.B16]\n")
		if name == "addMixedRow" {
			p("\tVLD1 (R0), [V4.B16, V5.B16]\n")
		}
		for i := range 2 {
			p("\t@ sub v%d.4s, v%d.4s, v%d.4s\n\t@ shl v%d.4s, v%d.4s, #8\n\t@ mla v%d.4s, v%d.4s, v17.4s\n", 2+i, 2+i, i, i, i, i, 2+i)
			if name == "addMixedRow" {
				p("\t@ add v%d.4s, v%d.4s, v%d.4s\n", i, i, 4+i)
			}
		}
		p("\tVST1.P [V0.B16, V1.B16], 32(R0)\n\tSUBS $1, R3\n\tBNE loop\n\tRET\n\n")
	}

	const luma, redCr, greenCb, greenCr, blueCb, red, green, blue, flip = 16, 17, 18, 19, 20, 21, 22, 23, 24
	p("// func showRow(dst *byte, y, cb, cr *uint32, blocks int, c *Colours)\nTEXT ·showRow(SB), NOSPLIT, $0-48\n")
	p("\tMOVD dst+0(FP), R0\n\tMOVD y+8(FP), R1\n\tMOVD cb+16(FP), R2\n\tMOVD cr+24(FP), R4\n\tMOVD blocks+32(FP), R3\n\tMOVD c+40(FP), R5\n")
	for i := range 9 {
		p("\t@ ldr q%d, [x5, #%d]\n", luma+i, 32*i)
	}
	p("\tVMOVI $255, V7.B8\nloop:\n")
	p("\tVLD1.P 32(R1), [V0.B16, V1.B16]\n\tVLD1.P 32(R2), [V2.B16, V3.B16]\n\tVLD1.P 32(R4), [V27.B16, V28.B16]\n")
	for i := range 2 {
		y, u, v := i, 2+i, 27+i
		two := [2]string{"", "2"}[i]
		to := [2]string{"4h", "8h"}[i]
		for _, r := range []int{y, u, v} {
			p("\t@ eor v%d.16b, v%d.16b, v%d.16b\n", r, r, flip)
		}
		p("\t@ smull v29.2d, v%d.2s, v%d.2s\n\t@ smull2 v30.2d, v%d.4s, v%d.4s\n", y, luma, y, luma)
		// channel adds to luma what is given and leaves bits 40 and up of the
		// sums in to. They fit in 16 bits or are held at the ends.
		channel := func(d, add int, terms ...[2]int) {
			p("\t@ add v25.2d, v29.2d, v%d.2d\n\t@ add v26.2d, v30.2d, v%d.2d\n", add, add)
			for _, q := range terms {
				p("\t@ smlal v25.2d, v%d.2s, v%d.2s\n\t@ smlal2 v26.2d, v%d.4s, v%d.4s\n", q[0], q[1], q[0], q[1])
			}
			p("\t@ uzp2 v25.4s, v25.4s, v26.4s\n\t@ sqshrn%s v%d.%s, v25.4s, #8\n", two, d, to)
		}
		channel(4, blue, [2]int{u, blueCb})
		channel(5, green, [2]int{u, greenCb}, [2]int{v, greenCr})
		channel(6, red, [2]int{v, redCr})
	}
	for d := 4; d < 7; d++ {
		p("\t@ sqxtun v%d.8b, v%d.8h\n", d, d)
	}
	p("\tVST4.P [V4.B8, V5.B8, V6.B8, V7.B8], 32(R0)\n\tSUBS $1, R3\n\tBNE loop\n\tRET\n\n")

	tone(p)

	// The rows in the order of the weights 9 9 -1 -1 4 -2 -2.
	terms := []struct {
		name   string
		weight int // the register of it
	}{{"umull", 16}, {"umlal", 16}, {"umlsl", 17}, {"umlsl", 17}, {"umlal", 18}, {"umlsl", 19}, {"umlsl", 19}}
	for _, words := range []bool{false, true} {
		name, size, wide, lo, hi, dup := "fillBytes", 24, "8h", "8b", "16b", "16b"
		if words {
			name, size, wide, lo, hi, dup = "fillWords", 28, "4s", "4h", "8h", "8h"
		}
		args := ""
		if words {
			args = ", down uint32"
		}
		p("// func %s(dst *uint16, rows *[7]*byte, blocks int%s)\nTEXT ·%s(SB), NOSPLIT, $0-%d\n", name, args, name, size)
		p("\tMOVD dst+0(FP), R0\n\tMOVD rows+8(FP), R1\n\tMOVD blocks+16(FP), R3\n")
		for i := range 7 {
			p("\tMOVD %d(R1), R%d\n", 8*i, 8+i)
		}
		for i, v := range []int{9, 1, 4, 2} {
			p("\tMOVD $%d, R7\n\t@ dup v%d.%s, w7\n", v, 16+i, dup)
		}
		if words {
			p("\tLSL $1, R3\n\tMOVW down+24(FP), R7\n\tNEG R7, R7\n\t@ dup v20.4s, w7\n")
		} else {
			p("\tMOVD $4080, R7\n\t@ dup v20.8h, w7\n\t@ eor v21.16b, v21.16b, v21.16b\n")
		}
		p("loop:\n")
		for i, t := range terms {
			p("\tVLD1.P 16(R%d), [V2.B16]\n", 8+i)
			p("\t@ %s v0.%s, v2.%s, v%d.%s\n\t@ %s2 v1.%s, v2.%s, v%d.%s\n", t.name, wide, lo, t.weight, lo, t.name, wide, hi, t.weight, hi)
		}
		if words {
			p("\t@ sshl v0.4s, v0.4s, v20.4s\n\t@ sshl v1.4s, v1.4s, v20.4s\n\t@ sqxtun v0.4h, v0.4s\n\t@ sqxtun2 v0.8h, v1.4s\n")
			p("\tVST1.P [V0.B16], 16(R0)\n")
		} else {
			for i := range 2 {
				p("\t@ smax v%d.8h, v%d.8h, v21.8h\n\t@ smin v%d.8h, v%d.8h, v20.8h\n", i, i, i, i)
			}
			p("\tVST1.P [V0.B16, V1.B16], 32(R0)\n")
		}
		p("\tSUBS $1, R3\n\tBNE loop\n\tRET\n")
		if !words {
			p("\n")
		}
	}
	return b.String()
}

// tone writes toneRow. It does 4 pixels at a time.
func tone(p func(string, ...any)) {
	const zero, top, one, half, alpha, gamut = 15, 14, 13, 12, 11, 20 // gamut takes v20 to v28
	three := func(name string, d, n, m int) { p("\t@ %s v%d.4s, v%d.4s, v%d.4s\n", name, d, n, m) }
	two := func(name string, d, n int) { p("\t@ %s v%d.4s, v%d.4s\n", name, d, n) }
	// look reads the table at a register for each element of v, which is held
	// from 0 to 1023 first, so that nothing outside of the table is read.
	look := func(v, table int) {
		three("fmax", v, v, zero)
		three("fmin", v, v, top)
		two("fcvtzs", 7, v)
		two("scvtf", 8, 7)
		three("fsub", v, v, 8)
		p("\tVMOV V7.D[0], R9\n\tVMOV V7.D[1], R10\n")
		for i := range 2 {
			p("\tMOVWU R%d, R11\n\tFMOVD (R%d)(R11<<3), F%d\n", 9+i, table, 8+i)
			p("\tLSR $32, R%d\n\tADD R%d<<3, R%d, R12\n\tVLD1 (R12), V%d.D[1]\n", 9+i, 9+i, table, 8+i)
		}
		three("uzp1", 7, 8, 9)
		three("uzp2", 8, 8, 9)
		three("fmul", 8, 8, v)
		three("fadd", v, 7, 8)
	}

	p("// func toneRow(dst *byte, y, cb, cr *uint32, blocks int, c *Tones)\nTEXT ·toneRow(SB), NOSPLIT, $0-48\n")
	p("\tMOVD dst+0(FP), R0\n\tMOVD y+8(FP), R1\n\tMOVD cb+16(FP), R2\n\tMOVD cr+24(FP), R4\n\tMOVD blocks+32(FP), R3\n\tMOVD c+40(FP), R5\n")
	p("\tLSL $1, R3\n\tMOVD 832(R5), R6\n\tMOVD 840(R5), R7\n\tMOVD 848(R5), R8\n")
	p("\t@ eor v%d.16b, v%d.16b, v%d.16b\n\t@ ldr q%d, [x5, #672]\n\t@ ldr q%d, [x5, #704]\n\t@ ldr q%d, [x5, #736]\n", zero, zero, zero, top, one, half)
	p("\tMOVD $0xff000000, R9\n\t@ dup v%d.4s, w9\n", alpha)
	for i := range 9 {
		p("\t@ ldr q%d, [x5, #%d]\n", gamut+i, 384+32*i)
	}
	p("loop:\n\tVLD1.P 16(R1), [V0.B16]\n\tVLD1.P 16(R2), [V1.B16]\n\tVLD1.P 16(R4), [V2.B16]\n")
	for i := range 3 {
		two("ucvtf", i, i)
	}
	for i := range 3 { // the coded values, in v3 to v5
		for k := range 4 {
			p("\t@ ldr q7, [x5, #%d]\n", 128*i+32*k)
			switch k {
			case 0:
				three("fmul", 3+i, 0, 7)
			case 3:
				three("fadd", 3+i, 3+i, 7)
			default:
				three("fmul", 7, k, 7)
				three("fadd", 3+i, 3+i, 7)
			}
		}
	}
	three("fmax", 6, 3, 4)
	three("fmax", 6, 6, 5)
	look(6, 7)
	for i := 3; i < 6; i++ {
		look(i, 6)
		three("fmul", i, i, 6)
	}
	for i := range 3 {
		three("fmul", i, 3, gamut+3*i)
		for k := 1; k < 3; k++ {
			three("fmul", 7, 3+k, gamut+3*i+k)
			three("fadd", i, i, 7)
		}
		three("fmax", i, i, zero)
		three("fmin", i, i, one)
		two("fsqrt", i, i)
		three("fmul", i, i, top)
		look(i, 8)
		three("fadd", i, i, half)
		two("fcvtzs", i, i)
	}
	p("\t@ shl v0.4s, v0.4s, #16\n\t@ shl v1.4s, v1.4s, #8\n")
	p("\t@ orr v0.16b, v0.16b, v1.16b\n\t@ orr v0.16b, v0.16b, v2.16b\n\t@ orr v0.16b, v0.16b, v%d.16b\n", alpha)
	p("\tVST1.P [V0.B16], 16(R0)\n\tSUBS $1, R3\n\tBNE loop\n\tRET\n\n")
}
