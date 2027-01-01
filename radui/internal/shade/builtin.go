package shade

import "strings"

// each1 are the functions that work on each number of one argument, and
// whether whole numbers are allowed too.
var each1 = map[string]struct {
	op    opcode
	whole bool
}{
	"sin": {oSin, false}, "cos": {oCos, false}, "tan": {oTan, false}, "asin": {oAsin, false}, "acos": {oAcos, false},
	"exp": {oExp, false}, "exp2": {oExp2, false}, "log": {oLog, false}, "log2": {oLog2, false},
	"sqrt": {oSqrt, false}, "inversesqrt": {oInvSqrt, false}, "abs": {oAbs, true}, "sign": {oSign, true},
	"floor": {oFloor, false}, "ceil": {oCeil, false}, "trunc": {oTrunc, false}, "round": {oRound, false},
	"roundEven": {oRound, false}, "fract": {oFract, false}, "dFdx": {oDx, false}, "dFdy": {oDy, false},
}

// each2 are those of more arguments. A letter for each says whether it can be
// a single number where the first vector isn't: s if so, v if not.
var each2 = map[string]struct {
	op    opcode
	args  string
	whole bool
}{
	"pow": {oPow, "vv", false}, "mod": {oMod, "vs", false}, "min": {oMin, "vs", true}, "max": {oMax, "vs", true},
	"step": {oStep, "sv", false}, "clamp": {oClamp, "vss", true}, "mix": {oMix, "vvs", false}, "smoothstep": {oSmooth, "ssv", false},
}

var compares = map[string]opcode{
	"lessThan": oLess, "lessThanEqual": oLessEq, "greaterThan": oLess, "greaterThanEqual": oLessEq, "equal": oEq, "notEqual": oNotEq,
}

// builtin calls one of the language's own functions. It returns nil if there
// is none of that name.
func (p *parser) builtin(t token, args []Expr) Expr {
	name := t.text
	types := make([]*Type, len(args))
	for i, a := range args {
		types[i] = a.Type()
		if types[i] == voidType {
			t.fail("an argument of %s has no value", name)
		}
	}
	bad := func() { t.fail("there is no %s for (%s)", name, joinTypes(args)) }
	need := func(n int) {
		if len(args) != n {
			t.fail("%s takes %s, not %d", name, count(n, "argument"), len(args))
		}
	}
	floats := func() {
		for i, a := range args {
			if types[i].isInt() {
				args[i] = p.convert(a, kFloat)
				types[i] = args[i].Type()
			}
			if !types[i].isFloat() || types[i].isMatrix() {
				bad()
			}
		}
	}
	call := func(ty *Type, op opcode) Expr { return p.fold(&Call{ty, op, args}, args...) }

	if f, ok := each1[name]; ok {
		need(1)
		if !f.whole || !types[0].isInt() {
			floats()
		}
		if f.whole && types[0].Kind == kUint {
			bad()
		}
		return call(types[0], f.op)
	}
	if f, ok := each2[name]; ok {
		if name == "mix" && len(args) == 3 && types[2].Kind == kBool && types[2].basic() {
			if !same(types[0], types[1]) || !types[0].basic() || types[0].isMatrix() || types[0].Rows != types[2].Rows {
				bad()
			}
			// Part by part.
			var parts []Expr
			for i := range types[0].Rows {
				at := []uint8{uint8(i)}
				var x [3]Expr
				for j := range x {
					x[j] = args[j]
					if types[0].Rows > 1 {
						x[j] = swizzle(x[j], at)
					}
				}
				parts = append(parts, &Choose{x[2], x[1], x[0]})
			}
			if len(parts) == 1 {
				return parts[0]
			}
			return &Build{types[0], parts}
		}
		need(len(f.args))
		whole := f.whole
		for _, x := range types {
			whole = whole && x.isInt()
		}
		if !whole {
			floats()
		}
		ty := types[0]
		for i := range args {
			if types[i].Rows > ty.Rows {
				ty = types[i]
			}
		}
		for i := range args {
			if types[i].Kind != ty.Kind {
				if _, ok := args[i].(*Lit); !ok {
					bad()
				}
				args[i] = p.convert(args[i], ty.Kind)
			}
			if types[i].Rows == ty.Rows {
				continue
			}
			if types[i].Rows != 1 || f.args[i] != 's' {
				bad()
			}
			args[i] = swizzle(args[i], make([]uint8, ty.Rows))
		}
		return call(ty, f.op)
	}
	if op, ok := compares[name]; ok {
		need(2)
		if types[0].isInt() != types[1].isInt() {
			floats()
		}
		if types[0] != types[1] || !types[0].isVector() || types[0].Kind == kBool && op != oEq && op != oNotEq {
			bad()
		}
		if strings.HasPrefix(name, "greater") {
			args[0], args[1] = args[1], args[0]
		}
		return p.fold(&Binary{vector(kBool, types[0].Rows), op, args[0], args[1]}, args...)
	}
	switch name {
	case "atan":
		floats()
		if len(args) == 1 {
			return call(types[0], oAtan)
		}
		need(2)
		if types[0] != types[1] {
			bad()
		}
		return call(types[0], oAtan2)
	case "isnan", "isinf":
		need(1)
		floats()
		op := oIsNaN
		if name == "isinf" {
			op = oIsInf
		}
		return call(vector(kBool, types[0].Rows), op)
	case "dot", "length", "normalize", "cross":
		n := map[string]int{"dot": 2, "length": 1, "normalize": 1, "cross": 2}[name]
		need(n)
		floats()
		if n == 2 && types[0] != types[1] || name == "cross" && types[0].Rows != 3 {
			bad()
		}
		switch name {
		case "dot":
			return call(floatType, oDot)
		case "length":
			return call(floatType, oLength)
		case "normalize":
			return call(types[0], oNormalize)
		}
		return call(types[0], oCross)
	case "any", "all", "not":
		need(1)
		if types[0].Kind != kBool || !types[0].isVector() {
			bad()
		}
		switch name {
		case "any":
			return call(boolType, oAny)
		case "all":
			return call(boolType, oAll)
		}
		return p.fold(&Unary{oNot, args[0]}, args[0])
	case "radians", "degrees":
		need(1)
		floats()
		k := float32(0.017453292519943295)
		if name == "degrees" {
			k = 57.29577951308232
		}
		return p.binary("*", args[0], &Lit{floatType, []uint32{bits(k)}}, t)
	case "transpose", "matrixCompMult", "determinant", "inverse":
		n := 1
		if name == "matrixCompMult" {
			n = 2
		}
		need(n)
		if !types[0].isMatrix() || types[n-1] != types[0] {
			bad()
		}
		switch name {
		case "transpose":
			return call(types[0], oTranspose)
		case "matrixCompMult":
			return p.fold(&Binary{types[0], oMul, args[0], args[1]}, args...)
		}
		return p.prelude(name, types[0], args)
	case "floatBitsToInt", "floatBitsToUint", "intBitsToFloat", "uintBitsToFloat":
		need(1)
		from, to := kFloat, kInt
		switch name {
		case "floatBitsToUint":
			to = kUint
		case "intBitsToFloat":
			from, to = kInt, kFloat
		case "uintBitsToFloat":
			from, to = kUint, kFloat
		}
		if types[0].Kind != from || !types[0].basic() || types[0].isMatrix() {
			bad()
		}
		return call(vector(to, types[0].Rows), oSame)
	case "texture", "textureLod", "textureGrad":
		// There are no smaller versions of a picture, so what chooses one of
		// them is left out.
		most := map[string]int{"texture": 3, "textureLod": 3, "textureGrad": 4}[name]
		if len(args) < 2 || len(args) > most || types[0].Kind != kSampler {
			bad()
		}
		if types[1].Rows == 3 && types[1].isFloat() && types[1].Cols == 1 {
			t.fail("a sampler2D is read at a vec2: there are only textures with two sides")
		}
		if types[1] != vector(kFloat, 2) {
			bad()
		}
		args = args[:2]
		return &Call{vector(kFloat, 4), oTexture, args}
	case "texelFetch":
		if len(args) == 2 {
			args = append(args, zero(intType))
			types = append(types, intType)
		}
		need(3)
		if types[0].Kind != kSampler || types[1] != vector(kInt, 2) || types[2] != intType {
			bad()
		}
		args = args[:2]
		return &Call{vector(kFloat, 4), oFetch, args}
	case "textureSize":
		if len(args) == 0 || len(args) > 2 || types[0].Kind != kSampler {
			bad()
		}
		args = args[:1]
		return &Call{vector(kInt, 2), oTexSize, args}
	case "outerProduct":
		need(2)
		floats()
		if types[0] != types[1] || !types[0].isVector() {
			bad()
		}
		return p.prelude(name, types[0], args)
	}
	if _, ok := preludes[name]; ok {
		floats()
		ty := types[0:]
		if len(ty) == 0 {
			bad()
		}
		for i := range args {
			if types[i] != ty[0] && !(name == "refract" && i == 2 && types[i] == floatType) {
				bad()
			}
		}
		return p.prelude(name, ty[0], args)
	}
	return nil
}

// preludes are functions that are written in the language itself. T is the
// type of the first argument.
var preludes = map[string]string{
	"distance":    `float distance(T a, T b) { return length(a - b); }`,
	"reflect":     `T reflect(T i, T n) { return i - 2.0 * dot(n, i) * n; }`,
	"faceforward": `T faceforward(T n, T i, T r) { return dot(r, i) < 0.0 ? n : -n; }`,
	"refract": `T refract(T i, T n, float eta) {
		float d = dot(n, i), k = 1.0 - eta * eta * (1.0 - d * d);
		return k < 0.0 ? T(0.0) : eta * i - (eta * d + sqrt(max(k, 0.0))) * n;
	}`,
	"fwidth": `T fwidth(T x) { return abs(dFdx(x)) + abs(dFdy(x)); }`,
	"sinh":   `T sinh(T x) { return 0.5 * (exp(x) - exp(-x)); }`,
	"cosh":   `T cosh(T x) { return 0.5 * (exp(x) + exp(-x)); }`,
	"tanh":   `T tanh(T x) { T e = exp(-2.0 * abs(x)); return sign(x) * (1.0 - e) / (1.0 + e); }`,
	"asinh":  `T asinh(T x) { return sign(x) * log(abs(x) + sqrt(x * x + 1.0)); }`,
	"acosh":  `T acosh(T x) { return log(x + sqrt(x * x - 1.0)); }`,
	"atanh":  `T atanh(T x) { return 0.5 * log((1.0 + x) / (1.0 - x)); }`,

	"outerProduct 2": `mat2 outerProduct(vec2 a, vec2 b) { return mat2(a * b.x, a * b.y); }`,
	"outerProduct 3": `mat3 outerProduct(vec3 a, vec3 b) { return mat3(a * b.x, a * b.y, a * b.z); }`,
	"outerProduct 4": `mat4 outerProduct(vec4 a, vec4 b) { return mat4(a * b.x, a * b.y, a * b.z, a * b.w); }`,
	"determinant 2":  `float determinant(mat2 m) { return m[0].x * m[1].y - m[1].x * m[0].y; }`,
	"determinant 3":  `float determinant(mat3 m) { return dot(m[0], cross(m[1], m[2])); }`,
	"determinant 4": `float determinant(mat4 m) {
		vec4 a = m[0].xxxy * m[1].yzwz - m[1].xxxy * m[0].yzwz;
		vec2 b = m[0].yz * m[1].ww - m[1].yz * m[0].ww;
		vec4 c = m[2].xxxy * m[3].yzwz - m[3].xxxy * m[2].yzwz;
		vec2 d = m[2].yz * m[3].ww - m[3].yz * m[2].ww;
		return a.x * d.y - a.y * d.x + a.z * c.w + a.w * c.z - b.x * c.y + b.y * c.x;
	}`,
	"inverse 2": `mat2 inverse(mat2 m) {
		float d = m[0].x * m[1].y - m[1].x * m[0].y;
		return mat2(m[1].y, -m[0].y, -m[1].x, m[0].x) / d;
	}`,
	"inverse 3": `mat3 inverse(mat3 m) {
		vec3 a = cross(m[1], m[2]), b = cross(m[2], m[0]), c = cross(m[0], m[1]);
		return transpose(mat3(a, b, c)) / dot(m[0], a);
	}`,
	"inverse 4": `mat4 inverse(mat4 m) {
		vec4 a = m[0].xxxy * m[1].yzwz - m[1].xxxy * m[0].yzwz;
		vec2 b = m[0].yz * m[1].ww - m[1].yz * m[0].ww;
		vec4 c = m[2].xxxy * m[3].yzwz - m[3].xxxy * m[2].yzwz;
		vec2 d = m[2].yz * m[3].ww - m[3].yz * m[2].ww;
		float k = 1.0 / (a.x * d.y - a.y * d.x + a.z * c.w + a.w * c.z - b.x * c.y + b.y * c.x);
		return k * mat4(
			m[1].y * d.y - m[1].z * d.x + m[1].w * c.w,
			-m[0].y * d.y + m[0].z * d.x - m[0].w * c.w,
			m[3].y * b.y - m[3].z * b.x + m[3].w * a.w,
			-m[2].y * b.y + m[2].z * b.x - m[2].w * a.w,
			-m[1].x * d.y + m[1].z * c.z - m[1].w * c.y,
			m[0].x * d.y - m[0].z * c.z + m[0].w * c.y,
			-m[3].x * b.y + m[3].z * a.z - m[3].w * a.y,
			m[2].x * b.y - m[2].z * a.z + m[2].w * a.y,
			m[1].x * d.x - m[1].y * c.z + m[1].w * c.x,
			-m[0].x * d.x + m[0].y * c.z - m[0].w * c.x,
			m[3].x * b.x - m[3].y * a.z + m[3].w * a.x,
			-m[2].x * b.x + m[2].y * a.z - m[2].w * a.x,
			-m[1].x * c.w + m[1].y * c.y - m[1].z * c.x,
			m[0].x * c.w - m[0].y * c.y + m[0].z * c.x,
			-m[3].x * a.w + m[3].y * a.y - m[3].z * a.x,
			m[2].x * a.w - m[2].y * a.y + m[2].z * a.x);
	}`,
}

// prelude calls a function of preludes, and reads it if that hasn't been done.
func (p *parser) prelude(name string, t *Type, args []Expr) Expr {
	key := name
	if _, ok := preludes[name]; !ok {
		key += " " + string(rune('0'+t.Rows)) // no name that a text can have
	}
	id := name + " " + t.String()
	if !p.ready[id] {
		p.ready[id] = true
		old := *p
		p.ts = lex(strings.NewReplacer("T(", t.String()+"(", "T ", t.String()+" ").Replace(preludes[key]))
		p.at, p.block, p.fn, p.loops, p.depth = 0, nil, nil, 0, 0
		p.scopes = []map[string]any{{}, {}}
		own := p.funcs
		p.funcs = map[string][]*Func{}
		p.external()
		for _, fs := range p.funcs {
			p.own = append(p.own, fs...)
		}
		p.ts, p.at, p.block, p.fn, p.loops, p.depth, p.scopes, p.funcs = old.ts, old.at, old.block, old.fn, old.loops, old.depth, old.scopes, own
	}
	at := p.ts[p.at]
	ats := make([]token, len(args))
	for i := range ats {
		ats[i] = at
	}
	for _, f := range p.own {
		if f.Name == name && fits(f, args, true) {
			return p.apply(f, args, ats)
		}
	}
	panic("shade: no " + id)
}
