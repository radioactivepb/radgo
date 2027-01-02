//go:build ignore

// This program is part of gen_neon.go. It compiles the transforms of AV1 and
// VP9 from their Go sources for 16-bit numbers, a whole vector of columns at
// once.
//
// That is exact if nothing in between leaves 16 bits, which the callers see
// to: no number in a transform is larger than what bound says times the sum of
// the absolute values of its input. Then the clamps of AV1 change nothing
// either, and are left out.
package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"math"
	"slices"
	"strings"
)

// form is a sum of products of values with constants.
type form struct {
	of map[v]int64
	// gain is by how much each number of the input counts in it.
	gain map[int]float64
}

// itx16 compiles one transform.
type itx16 struct {
	*vec
	consts *compiler // for its constants
	src    g
	dst    g
	used   int // numbers of the input that may not be zero
	vars   map[string]form
	rows   map[string]int // variables that are still in memory
	gains  map[v]map[int]float64
	bound  float64
	sums   map[[2]v]v
}

func (c *itx16) note(x v, gain map[int]float64) v {
	c.gains[x] = gain
	sum := 0.0
	for _, k := range gain {
		sum = max(sum, math.Abs(k))
	}
	c.bound = max(c.bound, sum)
	return x
}

func combine(a map[int]float64, ka float64, b map[int]float64, kb float64) map[int]float64 {
	r := map[int]float64{}
	for i, k := range a {
		r[i] += k * ka
	}
	for i, k := range b {
		r[i] += k * kb
	}
	return r
}

func (c *itx16) single(x v) form { return form{map[v]int64{x: 1}, c.gains[x]} }

func add(a form, b form, kb int64) form {
	r := form{map[v]int64{}, combine(a.gain, 1, b.gain, float64(kb))}
	for x, k := range a.of {
		r.of[x] = k
	}
	for x, k := range b.of {
		r.of[x] += k * kb
		if r.of[x] == 0 {
			delete(r.of, x)
		}
	}
	return r
}

// linear evaluates an expression. Constants that are added are dropped: they
// are for rounding.
func (c *itx16) linear(e ast.Expr) form {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return c.linear(e.X)
	case *ast.Ident:
		if row, ok := c.rows[e.Name]; ok {
			delete(c.rows, e.Name)
			f := form{}
			if row < c.used {
				f = c.single(c.note(c.load(c.src, row*c.bytes()), map[int]float64{row: 1}))
			}
			c.vars[e.Name] = f
		}
		f, ok := c.vars[e.Name]
		if !ok {
			panic("no variable " + e.Name)
		}
		return f
	case *ast.UnaryExpr:
		return add(form{}, c.linear(e.X), -1)
	case *ast.CallExpr:
		name := e.Fun.(*ast.Ident).Name
		switch name {
		case "int32", "int64":
			return c.linear(e.Args[0])
		case "max", "min": // of a bound and a number, or of that and a bound
			return c.linear(e.Args[1])
		}
	case *ast.BinaryExpr:
		if e.Op == token.SHR {
			n, _ := c.consts.constant(e.Y)
			f := c.linear(e.X)
			if len(f.of) == 0 {
				return form{}
			}
			scale := 1 / float64(int64(1)<<n)
			return c.single(c.note(c.rounded(f, int(n)), combine(f.gain, scale, nil, 0)))
		}
		if k, ok := c.consts.constant(e.X); ok && e.Op == token.MUL {
			return add(form{}, c.linear(e.Y), k)
		}
		if k, ok := c.consts.constant(e.Y); ok {
			if e.Op == token.MUL {
				return add(form{}, c.linear(e.X), k)
			}
			return c.linear(e.X)
		}
		a := c.linear(e.X)
		b := c.linear(e.Y)
		if e.Op == token.SUB {
			return add(a, b, -1)
		}
		return add(a, b, 1)
	}
	panic(fmt.Sprintf("can't compile %T", e))
}

func sorted(f form) (list []v) {
	for x := range f.of {
		list = append(list, x)
	}
	slices.Sort(list)
	return
}

// rounded is (f + 1<<(n-1)) >> n.
func (c *itx16) rounded(f form, n int) v {
	list := sorted(f)
	scale := int64(1) << (15 - n)
	if len(list) == 1 {
		if k := f.of[list[0]] * scale; k > -32768 && k < 32768 {
			return c.mulr16(list[0], c.k16(int(k)))
		}
	}
	if len(list) == 2 && math.Abs(float64(f.of[list[0]])) == math.Abs(float64(f.of[list[1]])) {
		a, b := list[0], list[1]
		if f.of[a] < 0 {
			a, b = b, a
		}
		if f.of[a] > 0 {
			k := f.of[a]
			return c.mulr16(c.vector(form{map[v]int64{a: 1, b: f.of[b] / k}, combine(f.gain, 1/float64(k), nil, 0)}), c.k16(int(k*scale)))
		}
	}
	var sum pair
	for i := 0; i < len(list); i += 2 {
		a, b, kb := list[i], list[i], int64(0)
		if i+1 < len(list) {
			b, kb = list[i+1], f.of[list[i+1]]
		}
		ka := f.of[a]
		if i == 0 {
			sum = c.products(a, int(ka), b, int(kb))
			continue
		}
		sum = c.both(sum, c.products(a, int(ka), b, int(kb)), c.add32)
	}
	return c.round(sum, n)
}

// products is a*ka + b*kb. The two such sums of a rotation share a step.
func (c *itx16) products(a v, ka int, b v, kb int) pair {
	if c.arm {
		if kb == 0 {
			return pair{
				c.op("", "smull {d}.4s, {a}.4h, {b}.4h", a, c.k16(ka)),
				c.op("", "smull2 {d}.4s, {a}.8h, {b}.8h", a, c.k16(ka)),
			}
		}
		return c.dotConst(a, ka, b, kb)
	}
	key := [2]v{a, b}
	lo, ok := c.sums[key]
	if !ok {
		z := c.zip(a, b)
		lo = z[0]
		if z[1] != z[0]+1 {
			panic("zip")
		}
		c.sums[key] = lo
	}
	k := c.pairs(ka, kb)
	return c.each(pair{lo, lo + 1}, func(a v) v { return c.op("VPMADDWD {b}, {a}, {d}", "", a, k) })
}

// vector is a form in a register.
func (c *itx16) vector(f form) v {
	list := sorted(f)
	switch len(list) {
	case 0:
		return c.zero()
	case 1:
		if f.of[list[0]] == 1 {
			return list[0]
		}
		return c.note(c.sub16(c.zero(), list[0]), f.gain)
	}
	a, b := list[0], list[1]
	if f.of[a] < 0 {
		a, b = b, a
	}
	if len(list) != 2 || f.of[a] != 1 || f.of[b]*f.of[b] != 1 {
		panic("too much for one addition")
	}
	if f.of[b] < 0 {
		return c.note(c.sub16(a, b), f.gain)
	}
	return c.note(c.add16(a, b), f.gain)
}

// plain reports whether an expression is a sum of variables only, which is
// to become a value of its own.
func plain(e ast.Expr) bool {
	found := true
	ast.Inspect(e, func(n ast.Node) bool {
		if b, ok := n.(*ast.BinaryExpr); ok && b.Op == token.MUL {
			found = false
		}
		return found
	})
	return found
}

func (c *itx16) compile(list []ast.Stmt) {
	for _, s := range list {
		if d, ok := s.(*ast.DeclStmt); ok {
			c.consts.addConsts(d.Decl.(*ast.GenDecl))
			continue
		}
		a := s.(*ast.AssignStmt)
		if id, ok := a.Lhs[0].(*ast.Ident); ok && id.Name == "_" {
			continue
		}
		var values []form
		for i, e := range a.Rhs {
			if call, ok := e.(*ast.CallExpr); ok && len(call.Args) == 1 {
				if row, ok := c.consts.row(call.Args[0]); ok {
					c.rows[a.Lhs[i].(*ast.Ident).Name] = row
					values = append(values, form{})
					continue
				}
			}
			if row, ok := c.consts.row(e); ok {
				c.rows[a.Lhs[i].(*ast.Ident).Name] = row
				values = append(values, form{})
				continue
			}
			f := c.linear(e)
			if plain(e) && len(f.of) > 0 {
				f = c.single(c.vector(f))
			}
			values = append(values, f)
		}
		for i, f := range values {
			if row, ok := c.consts.row(a.Lhs[i]); ok {
				c.store(c.vector(f), c.dst, row*c.bytes(), c.bytes())
				continue
			}
			name := a.Lhs[i].(*ast.Ident).Name
			if _, ok := c.rows[name]; ok && a.Tok == token.DEFINE {
				continue
			}
			delete(c.rows, name)
			c.vars[name] = f
		}
	}
}

// transform16 is a transform to compile, for an input of which only the
// first used numbers may not be zero.
type transform16 struct {
	name       string
	file, from string
	n          int
	used       []int
}

var transforms16 = []transform16{
	{"av1DCT4", "../../av1/itx_gen.go", "idct4", 4, []int{4}},
	{"av1DCT8", "../../av1/itx_gen.go", "idct8", 8, []int{8}},
	{"av1DCT16", "../../av1/itx_gen.go", "idct16", 16, []int{8, 16}},
	{"av1DCT32", "../../av1/itx_gen.go", "idct32", 32, []int{8, 16, 32}},
	{"av1DCT64", "../../av1/itx_gen.go", "idct64", 64, []int{8, 16, 32}},
	{"av1ADST4", "../../av1/transform.go", "iadst4", 4, []int{4}},
	{"av1ADST8", "../../av1/itx_gen.go", "iadst8", 8, []int{8}},
	{"av1ADST16", "../../av1/itx_gen.go", "iadst16", 16, []int{8, 16}},
	{"vp9DCT4", "../../vp9/itx_gen.go", "idct4", 4, []int{4}},
	{"vp9DCT8", "../../vp9/itx_gen.go", "idct8", 8, []int{8}},
	{"vp9DCT16", "../../vp9/itx_gen.go", "idct16", 16, []int{8, 16}},
	{"vp9DCT32", "../../vp9/itx_gen.go", "idct32", 32, []int{8, 16, 32}},
	{"vp9ADST4", "../../vp9/transform.go", "iadst4", 4, []int{4}},
	{"vp9ADST8", "../../vp9/itx_gen.go", "iadst8", 8, []int{8}},
	{"vp9ADST16", "../../vp9/itx_gen.go", "iadst16", 16, []int{8, 16}},
}

// writeItx16 writes the transforms of 16-bit numbers. It stops if one has a bound
// above that of passes in residual.go.
func writeItx16(amd, arm *strings.Builder) {
	for _, t := range transforms16 {
		for _, used := range t.used {
			define(amd, arm, fmt.Sprintf("%sFrom%dWords", t.name, used), "dst, src *int16", func(c *vec) {
				k := newCompiler(false, t.n)
				k.source("../../av1/tables.go", "") // for its constants
				list := k.source(t.file, t.from)
				i := &itx16{vec: c, consts: k, used: used, vars: map[string]form{}, rows: map[string]int{}, gains: map[v]map[int]float64{}, sums: map[[2]v]v{}}
				i.dst = c.arg("dst", 0)
				i.src = c.arg("src", 8)
				i.compile(list)
				c.ret()
				if i.bound > 1.415 {
					panic(fmt.Sprintf("%s from %d: numbers grow by %.3f, which passes in residual.go doesn't allow for", t.name, used, i.bound))
				}
			})
		}
	}
}
