package shade

import (
	"encoding/binary"
	"math"
)

// SPIRV returns the effect for Vulkan 1.0. The fragment shader's name is main.
// In set 0 the block is binding 0, and the textures, together with their
// samplers, are the bindings from 1 on.
func (p *Program) SPIRV() (code []byte, err error) {
	if err := p.checkSamplers(); err != nil {
		return nil, err
	}
	defer func() {
		switch e := recover().(type) {
		case nil:
		case *Error:
			code, err = nil, e
		default:
			panic(e)
		}
	}()
	return newSpirv(p).module(), nil
}

// The instructions' numbers, from the SPIR-V specification.
const (
	spExtInstImport       = 11
	spExtInst             = 12
	spMemoryModel         = 14
	spEntryPoint          = 15
	spExecutionMode       = 16
	spCapability          = 17
	spTypeVoid            = 19
	spTypeBool            = 20
	spTypeInt             = 21
	spTypeFloat           = 22
	spTypeVector          = 23
	spTypeMatrix          = 24
	spTypeImage           = 25
	spTypeSampledImage    = 27
	spTypeArray           = 28
	spTypeStruct          = 30
	spTypePointer         = 32
	spTypeFunction        = 33
	spConstantTrue        = 41
	spConstantFalse       = 42
	spConstant            = 43
	spConstantComposite   = 44
	spConstantNull        = 46
	spFunction            = 54
	spFunctionParameter   = 55
	spFunctionEnd         = 56
	spFunctionCall        = 57
	spVariable            = 59
	spLoad                = 61
	spStore               = 62
	spAccessChain         = 65
	spDecorate            = 71
	spMemberDecorate      = 72
	spVectorExtract       = 77
	spVectorShuffle       = 79
	spCompositeConstruct  = 80
	spCompositeExtract    = 81
	spTranspose           = 84
	spImageSampleLod      = 88
	spImageFetch          = 95
	spImage               = 100
	spImageQuerySizeLod   = 103
	spConvertFToU         = 109
	spConvertFToS         = 110
	spConvertSToF         = 111
	spConvertUToF         = 112
	spBitcast             = 124
	spSNegate             = 126
	spFNegate             = 127
	spIAdd                = 128
	spFAdd                = 129
	spISub                = 130
	spFSub                = 131
	spIMul                = 132
	spFMul                = 133
	spUDiv                = 134
	spSDiv                = 135
	spFDiv                = 136
	spUMod                = 137
	spSRem                = 138
	spMatrixTimesScalar   = 143
	spVectorTimesMatrix   = 144
	spMatrixTimesVector   = 145
	spMatrixTimesMatrix   = 146
	spDot                 = 148
	spAny                 = 154
	spAll                 = 155
	spLogicalEqual        = 164
	spLogicalNotEqual     = 165
	spLogicalOr           = 166
	spLogicalAnd          = 167
	spLogicalNot          = 168
	spSelect              = 169
	spIEqual              = 170
	spINotEqual           = 171
	spUGreaterThan        = 172
	spULessThan           = 176
	spSLessThan           = 177
	spULessThanEqual      = 178
	spSLessThanEqual      = 179
	spFOrdEqual           = 180
	spFUnordNotEqual      = 183
	spFOrdLessThan        = 184
	spFOrdGreaterThan     = 186
	spFOrdLessThanEqual   = 188
	spFOrdGreaterEqual    = 190
	spShiftRightLogical   = 194
	spShiftRightArithm    = 195
	spShiftLeftLogical    = 196
	spBitwiseOr           = 197
	spBitwiseXor          = 198
	spBitwiseAnd          = 199
	spNot                 = 200
	spDPdx                = 207
	spDPdy                = 208
	spLoopMerge           = 246
	spSelectionMerge      = 247
	spLabel               = 248
	spBranch              = 249
	spBranchConditional   = 250
	spKill                = 252
	spReturn              = 253
	spReturnValue         = 254
	spUnreachable         = 255
	storeUniformConstant  = 0
	storeInput            = 1
	storeUniform          = 2
	storeOutput           = 3
	storePrivate          = 6
	storeFunction         = 7
	decorationBlock       = 2
	decorationArrayStride = 6
	decorationBuiltIn     = 11
	decorationLocation    = 30
	decorationBinding     = 33
	decorationSet         = 34
	decorationOffset      = 35
	builtInFragCoord      = 15

	// Of GLSL.std.450.
	exRoundEven  = 2
	exTrunc      = 3
	exFAbs       = 4
	exSAbs       = 5
	exFloor      = 8
	exCeil       = 9
	exSin        = 13
	exCos        = 14
	exTan        = 15
	exAsin       = 16
	exAcos       = 17
	exAtan       = 18
	exAtan2      = 25
	exExp        = 27
	exLog        = 28
	exExp2       = 29
	exLog2       = 30
	exSqrt       = 31
	exInvSqrt    = 32
	exUMin       = 38
	exSMin       = 39
	exUMax       = 41
	exSMax       = 42
	exLength     = 66
	exCross      = 68
	exNMin       = 79
	exNMax       = 80
	spirvVersion = 1 << 16 // 1.0
)

type spirv struct {
	p       *Program
	next    uint32
	types   []uint32 // types, constants and global variables, in one part
	marks   []uint32 // decorations
	vars    []uint32 // of the function
	b       []uint32 // its code
	funcs   []uint32
	known   map[string]uint32 // what types has
	ids     map[*Type]uint32
	where   map[*Var]uint32 // pointers
	params  map[*Var]uint32 // values of parameters that aren't written to
	tables  map[*Lit]uint32
	fns     map[*Func]uint32
	rows    map[*Var]int
	std     uint32
	block   uint32
	place   uint32
	left    uint32  // of the ration, if loops are counted
	counted []*Loop // around, with their Until
	begun   map[*Type]uint32
	loops   []spLoop
	stopped bool // the block has its end
}

type spLoop struct{ merge, next uint32 }

func newSpirv(p *Program) *spirv {
	s := &spirv{
		p: p, known: map[string]uint32{}, ids: map[*Type]uint32{}, where: map[*Var]uint32{}, params: map[*Var]uint32{},
		tables: map[*Lit]uint32{}, fns: map[*Func]uint32{},
	}
	s.rows, _ = p.rows()
	return s
}

func (s *spirv) id() uint32 { s.next++; return s.next }

func put(to *[]uint32, op uint32, args ...uint32) {
	if len(args)+1 > math.MaxUint16 {
		tooMuch("it has a table that is too long for a graphics card")
	}
	*to = append(*to, uint32(len(args)+1)<<16|op)
	*to = append(*to, args...)
}

func chars(s string) (w []uint32) {
	b := append([]byte(s), 0)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	for i := 0; i < len(b); i += 4 {
		w = append(w, binary.LittleEndian.Uint32(b[i:]))
	}
	return w
}

// once writes a type or constant that isn't there yet. The result is the
// argument number at.
func (s *spirv) once(op uint32, at int, args ...uint32) uint32 {
	key := make([]byte, 0, 4*len(args)+8)
	key = binary.LittleEndian.AppendUint32(key, op)
	for _, a := range args {
		key = binary.LittleEndian.AppendUint32(key, a)
	}
	id := s.known[string(key)]
	if id == 0 {
		id = s.id()
		s.known[string(key)] = id
		all := append(append(append([]uint32{}, args[:at]...), id), args[at:]...)
		put(&s.types, op, all...)
	}
	return id
}

func (s *spirv) typ(t *Type) uint32 {
	if id := s.ids[t]; id != 0 {
		return id
	}
	var id uint32
	switch {
	case t.Elem != nil:
		id = s.once(spTypeArray, 0, s.typ(t.Elem), s.uint(uint32(t.Len)))
	case t.Struct != nil:
		var fs []uint32
		for _, f := range t.Struct.Fields {
			fs = append(fs, s.typ(f.Type))
		}
		// Two that are alike can be one.
		id = s.once(spTypeStruct, 0, fs...)
	case t.Cols > 1:
		id = s.once(spTypeMatrix, 0, s.typ(vector(kFloat, t.Rows)), uint32(t.Cols))
	case t.Rows > 1:
		id = s.once(spTypeVector, 0, s.typ(vector(t.Kind, 1)), uint32(t.Rows))
	default:
		switch t.Kind {
		case kVoid:
			id = s.once(spTypeVoid, 0)
		case kBool:
			id = s.once(spTypeBool, 0)
		case kInt:
			id = s.once(spTypeInt, 0, 32, 1)
		case kUint:
			id = s.once(spTypeInt, 0, 32, 0)
		case kFloat:
			id = s.once(spTypeFloat, 0, 32)
		case kSampler:
			id = s.once(spTypeSampledImage, 0, s.image())
		}
	}
	s.ids[t] = id
	return id
}

func (s *spirv) image() uint32 {
	return s.once(spTypeImage, 0, s.typ(floatType), 1, 0, 0, 0, 1, 0)
}

func (s *spirv) pointer(storage uint32, t uint32) uint32 { return s.once(spTypePointer, 0, storage, t) }

func (s *spirv) uint(v uint32) uint32 { return s.once(spConstant, 1, s.typ(uintType), v) }
func (s *spirv) int(v int32) uint32   { return s.once(spConstant, 1, s.typ(intType), uint32(v)) }

// float returns a constant with all parts the same.
func (s *spirv) float(t *Type, v float32) uint32 { return s.fill(t, bits(v)) }

func (s *spirv) fill(t *Type, b uint32) uint32 {
	v := make([]uint32, t.size)
	for i := range v {
		v[i] = b
	}
	return s.constant(t, v)
}

func (s *spirv) constant(t *Type, v []uint32) uint32 {
	switch {
	case t.isScalar() && t.Kind == kBool:
		if v[0] != 0 {
			return s.once(spConstantTrue, 1, s.typ(t))
		}
		return s.once(spConstantFalse, 1, s.typ(t))
	case t.isScalar():
		return s.once(spConstant, 1, s.typ(t), v[0])
	case isZero(v):
		return s.once(spConstantNull, 1, s.typ(t))
	}
	args := []uint32{s.typ(t)}
	switch {
	case t.Elem != nil:
		for i := range t.Len {
			args = append(args, s.constant(t.Elem, v[i*t.Elem.size:][:t.Elem.size]))
		}
	case t.Struct != nil:
		for _, f := range t.Struct.Fields {
			args = append(args, s.constant(f.Type, v[f.at:][:f.Type.size]))
		}
	default:
		part := vector(t.Kind, 1)
		if t.isMatrix() {
			part = vector(t.Kind, t.Rows)
		}
		for i := 0; i < t.size; i += part.size {
			args = append(args, s.constant(part, v[i:][:part.size]))
		}
	}
	return s.once(spConstantComposite, 1, args...)
}

// op writes an instruction with a result.
func (s *spirv) op(op uint32, t *Type, args ...uint32) uint32 { return s.opOf(op, s.typ(t), args...) }

func (s *spirv) opOf(op, t uint32, args ...uint32) uint32 {
	id := s.id()
	put(&s.b, op, append([]uint32{t, id}, args...)...)
	if len(s.b)+len(s.funcs) > maxOutput/4 {
		tooMuch("it becomes too long for a graphics card")
	}
	return id
}

func (s *spirv) ext(n uint32, t *Type, args ...uint32) uint32 {
	return s.op(spExtInst, t, append([]uint32{s.std, n}, args...)...)
}

func (s *spirv) label(id uint32) {
	put(&s.b, spLabel, id)
	s.stopped = false
}

func (s *spirv) stop(op uint32, args ...uint32) {
	if !s.stopped {
		put(&s.b, op, args...)
		s.stopped = true
	}
}

func (s *spirv) module() []byte {
	s.std = s.id()
	main := s.id()
	void := s.typ(voidType)

	// The block.
	_, rows := s.p.rows()
	table := s.id()
	put(&s.types, spTypeArray, table, s.typ(vector(kUint, 4)), s.uint(uint32(rows)))
	put(&s.marks, spDecorate, table, decorationArrayStride, 16)
	block := s.id()
	put(&s.types, spTypeStruct, block, table)
	put(&s.marks, spDecorate, block, decorationBlock)
	put(&s.marks, spMemberDecorate, block, 0, decorationOffset, 0)
	global := func(storage, t uint32) uint32 {
		id := s.id()
		put(&s.types, spVariable, s.pointer(storage, t), id, storage)
		return id
	}
	s.block = global(storeUniform, block)
	put(&s.marks, spDecorate, s.block, decorationSet, 0)
	put(&s.marks, spDecorate, s.block, decorationBinding, 0)

	binding := uint32(1)
	for _, v := range s.p.Inputs {
		if v.Type.Kind != kSampler {
			continue
		}
		s.where[v] = global(storeUniformConstant, s.typ(samplerType))
		put(&s.marks, spDecorate, s.where[v], decorationSet, 0)
		put(&s.marks, spDecorate, s.where[v], decorationBinding, binding)
		binding++
	}
	vec4 := vector(kFloat, 4)
	at := global(storeInput, s.typ(vec4))
	put(&s.marks, spDecorate, at, decorationBuiltIn, builtInFragCoord)
	out := global(storeOutput, s.typ(vec4))
	put(&s.marks, spDecorate, out, decorationLocation, 0)
	s.place = global(storePrivate, s.typ(vec4))
	if s.p.work.Counted {
		s.left = global(storePrivate, s.typ(intType))
	}
	for _, v := range s.p.Globals {
		if fixedValue(v) == nil {
			s.where[v] = global(storePrivate, s.typ(v.Type))
		}
	}
	for _, f := range s.p.Funcs {
		s.function(f)
	}

	// main
	fn := s.once(spTypeFunction, 0, void)
	s.begin()
	xy := s.op(spLoad, vec4, at)
	height := s.op(spBitcast, floatType, s.op(spCompositeExtract, uintType, s.row(0), 1))
	x := s.op(spCompositeExtract, floatType, xy, 0)
	y := s.op(spFSub, floatType, height, s.op(spCompositeExtract, floatType, xy, 1))
	put(&s.b, spStore, s.place, s.op(spCompositeConstruct, vec4, x, y, s.float(floatType, 0), s.float(floatType, 1)))
	if s.left != 0 {
		put(&s.b, spStore, s.left, s.op(spBitcast, intType, s.op(spCompositeExtract, uintType, s.row(0), rationAt)))
	}
	for _, v := range s.p.Globals {
		if fixedValue(v) == nil {
			put(&s.b, spStore, s.where[v], s.value(v.Init, v.Type))
		}
	}
	c := s.local(vec4)
	put(&s.b, spStore, c, s.constant(vec4, make([]uint32, 4)))
	s.op(spFunctionCall, voidType, s.fns[s.p.Main], c, s.op(spCompositeConstruct, vector(kFloat, 2), x, y))
	if s.left != 0 {
		kill, further := s.id(), s.id()
		short := s.op(spSLessThanEqual, boolType, s.op(spLoad, intType, s.left), s.int(0))
		put(&s.b, spSelectionMerge, further, 0)
		s.stop(spBranchConditional, short, kill, further)
		s.label(kill)
		s.stop(spKill)
		s.label(further)
	}
	v := s.op(spLoad, vec4, c)
	v = s.op(spSelect, vec4, s.noNumber(vec4, v), s.float(vec4, 0), v)
	v = s.ext(exNMin, vec4, s.ext(exNMax, vec4, v, s.float(vec4, -halfMost)), s.float(vec4, halfMost))
	put(&s.b, spStore, out, v)
	s.stop(spReturn)
	s.end(main, void, fn, nil)

	m := []uint32{0x07230203, spirvVersion, 0, 0, 0}
	put(&m, spCapability, 1)  // Shader
	put(&m, spCapability, 50) // ImageQuery
	put(&m, spExtInstImport, append([]uint32{s.std}, chars("GLSL.std.450")...)...)
	put(&m, spMemoryModel, 0, 1)
	put(&m, spEntryPoint, append(append([]uint32{4, main}, chars("main")...), at, out)...)
	put(&m, spExecutionMode, main, 7) // OriginUpperLeft
	m[3] = s.next + 1
	m = append(append(append(m, s.marks...), s.types...), s.funcs...)
	b := make([]byte, 0, 4*len(m))
	for _, w := range m {
		b = binary.LittleEndian.AppendUint32(b, w)
	}
	return b
}

func (s *spirv) begin() {
	s.vars, s.b, s.stopped, s.loops = nil, nil, false, nil
	s.begun = map[*Type]uint32{}
}

func (s *spirv) end(id, result, fn uint32, params []uint32) {
	put(&s.funcs, spFunction, result, id, 0, fn)
	s.funcs = append(s.funcs, params...)
	put(&s.funcs, spLabel, s.id())
	s.funcs = append(append(s.funcs, s.vars...), s.b...)
	put(&s.funcs, spFunctionEnd)
}

// local makes a variable of the function.
func (s *spirv) local(t *Type) uint32 {
	id := s.id()
	put(&s.vars, spVariable, s.pointer(storeFunction, s.typ(t)), id, storeFunction)
	return id
}

// scratch returns a variable for one value on its way.
func (s *spirv) scratch(t *Type) uint32 {
	if s.begun[t] == 0 {
		s.begun[t] = s.local(t)
	}
	return s.begun[t]
}

func (s *spirv) function(f *Func) {
	s.begin()
	kinds := []uint32{s.typ(f.Result)}
	var params []uint32
	for _, v := range f.Params {
		var t uint32
		switch {
		case v.Type.Kind == kSampler:
			t = s.pointer(storeUniformConstant, s.typ(v.Type))
		case v.out:
			t = s.pointer(storeFunction, s.typ(v.Type))
		default:
			t = s.typ(v.Type)
		}
		id := s.id()
		kinds = append(kinds, t)
		put(&params, spFunctionParameter, t, id)
		switch {
		case v.Type.Kind == kSampler || v.out:
			s.where[v] = id
		case v.written:
			s.where[v] = s.local(v.Type)
			put(&s.b, spStore, s.where[v], id)
		default:
			s.params[v] = id
		}
	}
	s.stmts(f.Body)
	if f.Result == voidType {
		s.stop(spReturn)
	} else {
		s.stop(spReturnValue, s.constant(f.Result, make([]uint32, f.Result.size)))
	}
	s.fns[f] = s.id()
	s.end(s.fns[f], s.typ(f.Result), s.once(spTypeFunction, 0, kinds...), params)
}

func (s *spirv) stmts(b []Stmt) {
	for _, x := range b {
		if s.stopped {
			return // nobody gets here
		}
		s.stmt(x)
	}
}

func (s *spirv) value(e Expr, t *Type) uint32 {
	if e == nil {
		return s.constant(t, make([]uint32, t.size))
	}
	return s.expr(e)
}

func (s *spirv) stmt(x Stmt) {
	switch x := x.(type) {
	case *Declare:
		v := s.value(x.Init, x.Var.Type)
		if s.where[x.Var] == 0 {
			s.where[x.Var] = s.local(x.Var.Type)
		}
		put(&s.b, spStore, s.where[x.Var], v)
	case *Assign:
		s.assign(x.To, s.expr(x.X))
	case *If:
		c := s.expr(x.Cond)
		then, other, merge := s.id(), s.id(), s.id()
		if len(x.Else) == 0 {
			other = merge
		}
		put(&s.b, spSelectionMerge, merge, 0)
		s.stop(spBranchConditional, c, then, other)
		s.label(then)
		s.stmts(x.Then)
		s.stop(spBranch, merge)
		if len(x.Else) > 0 {
			s.label(other)
			s.stmts(x.Else)
			s.stop(spBranch, merge)
		}
		s.label(merge)
	case *Loop:
		s.loop(x)
	case *Break:
		s.stop(spBranch, s.loops[len(s.loops)-1].merge)
	case *Continue:
		s.stop(spBranch, s.loops[len(s.loops)-1].next)
	case *Return:
		v := uint32(0)
		if x.X != nil {
			v = s.expr(x.X)
		}
		for _, l := range s.counted {
			s.takeOff(l)
		}
		if x.X == nil {
			s.stop(spReturn)
		} else {
			s.stop(spReturnValue, v)
		}
	case *Perform:
		r := s.apply(x.F, x.Args)
		if x.Dst != nil {
			put(&s.b, spStore, s.where[x.Dst], r)
		}
	}
}

func (s *spirv) loop(x *Loop) {
	var turns uint32
	if floatCounter(x) {
		turns = s.local(intType)
		put(&s.b, spStore, turns, s.int(0))
	}
	cond, until := x.Cond, x.Until
	if x.Ration == 0 {
		until = nil
	}
	if until != nil {
		cond = until.cond
		left := s.op(spLoad, intType, s.left)
		n := s.op(spIAdd, intType, s.op(spSDiv, intType, left, s.int(int32(x.Ration))), s.int(1))
		n = s.ext(exSMin, intType, n, s.int(int32(x.Max)))
		n = s.op(spSelect, intType, s.op(spSLessThan, boolType, s.int(0), left), n, s.int(0))
		s.where[until.end] = s.local(intType)
		put(&s.b, spStore, s.where[until.end], s.op(spIAdd, intType, s.int(until.first), s.op(spIMul, intType, s.int(until.by), n)))
		s.stmts(until.lower)
	}
	head, first, body := s.id(), s.id(), s.id()
	l := spLoop{merge: s.id(), next: s.id()}
	s.stop(spBranch, head)
	s.label(head)
	put(&s.b, spLoopMerge, l.merge, l.next, 0)
	s.stop(spBranch, first)
	s.label(first)
	s.loops = append(s.loops, l)
	s.stmts(x.Head)
	c := s.expr(cond)
	if turns != 0 {
		n := s.op(spLoad, intType, turns)
		put(&s.b, spStore, turns, s.op(spIAdd, intType, n, s.int(1)))
		c = s.op(spLogicalAnd, boolType, c, s.op(spSLessThan, boolType, n, s.int(int32(x.Max))))
	}
	each := x.Ration > 0 && until == nil // turn by turn
	if each {
		c = s.op(spLogicalAnd, boolType, c, s.op(spSLessThan, boolType, s.int(0), s.op(spLoad, intType, s.left)))
	}
	s.stop(spBranchConditional, c, body, l.merge)
	s.label(body)
	turn := x.Body
	if until != nil {
		s.counted = append(s.counted, x)
		turn = until.body
	}
	if each {
		put(&s.b, spStore, s.left, s.op(spISub, intType, s.op(spLoad, intType, s.left), s.int(int32(x.Ration))))
	}
	s.stmts(turn)
	s.stop(spBranch, l.next)
	s.loops = s.loops[:len(s.loops)-1]
	s.label(l.next)
	s.stmts(x.Next)
	s.stop(spBranch, head)
	s.label(l.merge)
	if until != nil {
		s.counted = s.counted[:len(s.counted)-1]
		s.takeOff(x)
	}
}

// takeOff takes the turns of a loop off the ration, with the one that it is in.
func (s *spirv) takeOff(l *Loop) {
	u := l.Until
	n := s.op(spISub, intType, s.op(spLoad, intType, s.where[u.of]), s.int(u.first))
	n = s.op(spIAdd, intType, s.op(spSDiv, intType, n, s.int(u.by)), s.int(1))
	n = s.op(spIMul, intType, n, s.int(int32(l.Ration)))
	put(&s.b, spStore, s.left, s.op(spISub, intType, s.op(spLoad, intType, s.left), n))
}

func (s *spirv) assign(to Expr, v uint32) {
	sw, ok := to.(*Swizzle)
	if !ok {
		put(&s.b, spStore, s.chain(to), v)
		return
	}
	t := sw.X.Type()
	if t.Rows == 1 {
		s.assign(sw.X, v)
		return
	}
	old := s.expr(sw.X)
	args := []uint32{old, v}
	if len(sw.At) == 1 {
		// A composite with one part changed.
		parts := make([]uint32, t.Rows)
		for i := range parts {
			if parts[i] = v; i != int(sw.At[0]) {
				parts[i] = s.op(spCompositeExtract, vector(t.Kind, 1), old, uint32(i))
			}
		}
		s.assign(sw.X, s.op(spCompositeConstruct, t, parts...))
		return
	}
	for i := range t.Rows {
		n := uint32(i)
		for j, a := range sw.At {
			if int(a) == i {
				n = uint32(t.Rows + j)
			}
		}
		args = append(args, n)
	}
	s.assign(sw.X, s.op(spVectorShuffle, t, args...))
}

// chain returns a pointer to a part of a variable, or 0 if e is none.
func (s *spirv) chain(e Expr) uint32 {
	storage := uint32(storeFunction)
	var path []uint32
	of := e
	for {
		switch x := of.(type) {
		case *Ref:
			p := s.where[x.Var]
			if p == 0 {
				return 0
			}
			if x.Var.place == pGlobal {
				storage = storePrivate
			}
			if len(path) == 0 {
				return p
			}
			args := []uint32{p}
			for i := len(path) - 1; i >= 0; i-- {
				args = append(args, path[i])
			}
			return s.opOf(spAccessChain, s.pointer(storage, s.typ(e.Type())), args...)
		case *Member:
			path = append(path, s.int(int32(x.N)))
			of = x.X
		case *Index:
			if _, ok := x.X.(*Swizzle); ok {
				return 0
			}
			if v := root(x.X); v == nil || s.where[v] == 0 {
				return 0
			}
			path = append(path, s.index(x))
			of = x.X
		default:
			return 0
		}
	}
}

func (s *spirv) index(x *Index) uint32 {
	if n, ok := element(x); ok {
		return s.int(int32(n))
	}
	last := x.X.Type().size/x.Type().size - 1
	return s.ext(exSMin, intType, s.ext(exSMax, intType, s.expr(x.I), s.int(0)), s.int(int32(last)))
}

// row loads a row of the block.
func (s *spirv) row(n int) uint32 {
	t := vector(kUint, 4)
	at := s.opOf(spAccessChain, s.pointer(storeUniform, s.typ(t)), s.block, s.int(0), s.int(int32(n)))
	return s.op(spLoad, t, at)
}

func (s *spirv) input(v *Var) uint32 {
	if v.Name == "gl_FragCoord" {
		return s.op(spLoad, v.Type, s.place)
	}
	from, to := vector(kUint, v.Type.Rows), vector(v.Type.Kind, v.Type.Rows)
	var cols []uint32
	for c := range v.Type.Cols {
		x := s.row(s.rows[v] + c)
		switch from.Rows {
		case 1:
			x = s.op(spCompositeExtract, from, x, 0)
		case 2, 3:
			x = s.op(spVectorShuffle, from, append([]uint32{x, x}, []uint32{0, 1, 2}[:from.Rows]...)...)
		}
		switch to.Kind {
		case kBool:
			x = s.op(spINotEqual, to, x, s.fill(from, 0))
		case kInt, kFloat:
			x = s.op(spBitcast, to, x)
		}
		cols = append(cols, x)
	}
	if len(cols) == 1 {
		return cols[0]
	}
	return s.op(spCompositeConstruct, v.Type, cols...)
}

func (s *spirv) apply(f *Func, args []Expr) uint32 {
	as := []uint32{s.fns[f]}
	for i, a := range args {
		if v := f.Params[i]; v.out || v.Type.Kind == kSampler {
			as = append(as, s.where[a.(*Ref).Var])
			continue
		}
		as = append(as, s.expr(a))
	}
	return s.op(spFunctionCall, f.Result, as...)
}

func (s *spirv) expr(e Expr) uint32 {
	t := e.Type()
	switch e := e.(type) {
	case *Lit:
		return s.constant(t, e.V)
	case *Ref:
		if l := fixedValue(e.Var); l != nil {
			return s.constant(t, l.V)
		}
		if e.Var.place == pInput {
			return s.input(e.Var)
		}
		if v := s.params[e.Var]; v != 0 {
			return v
		}
		return s.op(spLoad, t, s.where[e.Var])
	case *Member:
		if p := s.chain(e); p != 0 {
			return s.op(spLoad, t, p)
		}
		return s.op(spCompositeExtract, t, s.expr(e.X), uint32(e.N))
	case *Index:
		if p := s.chain(e); p != 0 {
			return s.op(spLoad, t, p)
		}
		if n, ok := element(e); ok {
			return s.op(spCompositeExtract, t, s.expr(e.X), uint32(n))
		}
		if e.X.Type().isVector() {
			x := s.expr(e.X)
			return s.op(spVectorExtract, t, x, s.index(e))
		}
		p := s.table(e.X)
		return s.op(spLoad, t, s.opOf(spAccessChain, s.pointer(storeFunction, s.typ(t)), p, s.index(e)))
	case *Swizzle:
		x := s.expr(e.X)
		if e.X.Type().Rows == 1 {
			return s.splat(t, x)
		}
		if len(e.At) == 1 {
			return s.op(spCompositeExtract, t, x, uint32(e.At[0]))
		}
		args := []uint32{x, x}
		for _, a := range e.At {
			args = append(args, uint32(a))
		}
		return s.op(spVectorShuffle, t, args...)
	case *Unary:
		x := s.expr(e.X)
		switch {
		case e.Op == oNeg && t.isInt():
			return s.op(spSNegate, t, x)
		case e.Op == oNeg:
			return s.columns(t, func(t *Type, part func(*Type, uint32) uint32) uint32 {
				return s.op(spFNegate, t, part(e.X.Type(), x))
			})
		case t.Kind == kBool:
			return s.op(spLogicalNot, t, x)
		}
		return s.op(spNot, t, x)
	case *Binary:
		return s.binary(e)
	case *Mul:
		op := uint32(spMatrixTimesMatrix)
		if !e.X.Type().isMatrix() {
			op = spVectorTimesMatrix
		} else if !e.Y.Type().isMatrix() {
			op = spMatrixTimesVector
		}
		x := s.expr(e.X)
		return s.op(op, t, x, s.expr(e.Y))
	case *Equal:
		x := s.expr(e.X)
		r := s.same(e.X.Type(), x, s.expr(e.Y))
		if e.Not {
			return s.op(spLogicalNot, t, r)
		}
		return r
	case *Convert:
		return s.convert(e.X.Type(), t, s.expr(e.X))
	case *Build:
		return s.build(e)
	case *Diagonal:
		x := s.expr(e.X)
		n, from := t.Rows, e.X.Type().Rows
		zero, one := s.float(floatType, 0), s.float(floatType, 1)
		var cols []uint32
		for c := range n {
			var col []uint32
			for r := range n {
				switch {
				case from == 1 && c == r:
					col = append(col, x)
				case from > 1 && c < from && r < from:
					col = append(col, s.op(spCompositeExtract, floatType, x, uint32(c), uint32(r)))
				case from > 1 && c == r:
					col = append(col, one)
				default:
					col = append(col, zero)
				}
			}
			cols = append(cols, s.op(spCompositeConstruct, vector(kFloat, n), col...))
		}
		return s.op(spCompositeConstruct, t, cols...)
	case *Call:
		return s.call(e)
	case *Apply:
		return s.apply(e.F, e.Args)
	case *Choose:
		c, x := s.expr(e.If), s.expr(e.X)
		return s.choose(t, c, x, s.expr(e.Y))
	}
	panic("shade: an unknown expression")
}

// table puts a value in a variable, so that a part of it can be picked while
// the effect runs. A constant stays there from the beginning of the function.
func (s *spirv) table(e Expr) uint32 {
	l, ok := e.(*Lit)
	if r, is := e.(*Ref); is {
		if v := fixedValue(r.Var); v != nil {
			l, ok = v, true
		}
	}
	if !ok {
		p := s.scratch(e.Type())
		put(&s.b, spStore, p, s.expr(e))
		return p
	}
	id := s.id()
	put(&s.vars, spVariable, s.pointer(storeFunction, s.typ(l.T)), id, storeFunction, s.constant(l.T, l.V))
	return id
}

func (s *spirv) splat(t *Type, x uint32) uint32 {
	if t.Rows == 1 {
		return x
	}
	args := make([]uint32, t.Rows)
	for i := range args {
		args[i] = x
	}
	return s.op(spCompositeConstruct, t, args...)
}

// columns works on a matrix column by column, and on all else as a whole.
// What part returns is a scalar where that is all there is.
func (s *spirv) columns(t *Type, f func(t *Type, part func(*Type, uint32) uint32) uint32) uint32 {
	if !t.isMatrix() {
		return f(t, func(_ *Type, x uint32) uint32 { return x })
	}
	col := vector(t.Kind, t.Rows)
	var cols []uint32
	for c := range t.Cols {
		cols = append(cols, f(col, func(of *Type, x uint32) uint32 {
			if !of.isMatrix() {
				return x
			}
			return s.op(spCompositeExtract, col, x, uint32(c))
		}))
	}
	return s.op(spCompositeConstruct, t, cols...)
}

// choose is c ? x : y with one bool.
func (s *spirv) choose(t *Type, c, x, y uint32) uint32 {
	switch {
	case t.isScalar():
		return s.op(spSelect, t, c, x, y)
	case t.isVector():
		return s.op(spSelect, t, s.splat(vector(kBool, t.Rows), c), x, y)
	}
	// Until SPIR-V 1.4 a value of more parts has to be put together.
	var parts []uint32
	for i, p := range partsOf(t) {
		a, b := s.op(spCompositeExtract, p, x, uint32(i)), s.op(spCompositeExtract, p, y, uint32(i))
		parts = append(parts, s.choose(p, c, a, b))
	}
	return s.op(spCompositeConstruct, t, parts...)
}

// partsOf lists the types of a matrix's columns, or of what an array or
// struct has.
func partsOf(t *Type) (parts []*Type) {
	switch {
	case t.Elem != nil:
		for range t.Len {
			parts = append(parts, t.Elem)
		}
	case t.Struct != nil:
		for _, f := range t.Struct.Fields {
			parts = append(parts, f.Type)
		}
	default:
		for range t.Cols {
			parts = append(parts, vector(t.Kind, t.Rows))
		}
	}
	return parts
}

func (s *spirv) same(t *Type, x, y uint32) uint32 {
	if t.isScalar() || t.isVector() {
		op := map[scalar]uint32{kBool: spLogicalEqual, kInt: spIEqual, kUint: spIEqual, kFloat: spFOrdEqual}[t.Kind]
		r := s.op(op, vector(kBool, t.Rows), x, y)
		if t.Rows > 1 {
			r = s.op(spAll, boolType, r)
		}
		return r
	}
	var r uint32
	for i, p := range partsOf(t) {
		q := s.same(p, s.op(spCompositeExtract, p, x, uint32(i)), s.op(spCompositeExtract, p, y, uint32(i)))
		if i > 0 {
			q = s.op(spLogicalAnd, boolType, r, q)
		}
		r = q
	}
	return r
}

func (s *spirv) build(e *Build) uint32 {
	t := e.T
	var args []uint32
	fits := true // each argument is a part as it is
	for _, a := range e.Args {
		args = append(args, s.expr(a))
		at := a.Type()
		if t.isMatrix() {
			fits = fits && !at.isMatrix() && at.Rows == t.Rows
		} else if t.basic() {
			fits = fits && !at.isMatrix()
		}
	}
	if len(args) == 1 && same(e.Args[0].Type(), t) {
		return args[0]
	}
	if fits {
		return s.op(spCompositeConstruct, t, args...)
	}
	one := vector(t.Kind, 1)
	var all []uint32
	for i, a := range e.Args {
		at := a.Type()
		switch {
		case at.Rows == 1:
			all = append(all, args[i])
		case at.isMatrix():
			for c := range at.Cols {
				for r := range at.Rows {
					all = append(all, s.op(spCompositeExtract, one, args[i], uint32(c), uint32(r)))
				}
			}
		default:
			for r := range at.Rows {
				all = append(all, s.op(spCompositeExtract, one, args[i], uint32(r)))
			}
		}
	}
	if !t.isMatrix() {
		return s.op(spCompositeConstruct, t, all...)
	}
	var cols []uint32
	for c := range t.Cols {
		cols = append(cols, s.op(spCompositeConstruct, vector(t.Kind, t.Rows), all[c*t.Rows:][:t.Rows]...))
	}
	return s.op(spCompositeConstruct, t, cols...)
}

func (s *spirv) binary(e *Binary) uint32 {
	xt, yt := e.X.Type(), e.Y.Type()
	x, y := s.expr(e.X), s.expr(e.Y)
	full := xt
	if yt.size > xt.size {
		full = yt
	}
	k := xt.Kind
	result := func(t *Type) *Type { return vector(e.T.Kind, t.Rows) }
	return s.columns(vectorOr(full, e.T), func(t *Type, part func(*Type, uint32) uint32) uint32 {
		side := func(of *Type, x uint32) uint32 {
			x = part(of, x)
			if of.Rows < t.Rows {
				x = s.splat(vector(of.Kind, t.Rows), x)
			}
			return x
		}
		arg := vector(k, t.Rows)
		a, b := side(xt, x), side(yt, y)
		switch e.Op {
		case oDiv, oMod:
			if k != kFloat {
				return s.divide(arg, e.Op, a, b)
			}
			if e.Op == oMod {
				return s.mod(arg, a, b)
			}
		case oMin, oMax:
			return s.least(arg, e.Op, a, b)
		case oShl, oShr:
			b = s.op(spBitwiseAnd, vector(yt.Kind, t.Rows), b, s.fill(vector(yt.Kind, t.Rows), 31))
		}
		return s.op(binarySpirv(e.Op, k), result(t), a, b)
	})
}

// vectorOr returns the matrix that comes out, or the type of the operands.
func vectorOr(operand, result *Type) *Type {
	if result.isMatrix() {
		return result
	}
	return operand
}

func binarySpirv(op opcode, k scalar) uint32 {
	i := map[scalar]int{kFloat: 0, kInt: 1, kUint: 2, kBool: 3}[k]
	r := map[opcode][4]uint32{
		oAdd: {spFAdd, spIAdd, spIAdd}, oSub: {spFSub, spISub, spISub}, oMul: {spFMul, spIMul, spIMul}, oDiv: {spFDiv},
		oAnd: {0, spBitwiseAnd, spBitwiseAnd, spLogicalAnd}, oOr: {0, spBitwiseOr, spBitwiseOr, spLogicalOr},
		oXor: {0, spBitwiseXor, spBitwiseXor, spLogicalNotEqual}, oShl: {0, spShiftLeftLogical, spShiftLeftLogical},
		oShr: {0, spShiftRightArithm, spShiftRightLogical}, oLess: {spFOrdLessThan, spSLessThan, spULessThan},
		oLessEq: {spFOrdLessThanEqual, spSLessThanEqual, spULessThanEqual},
		oEq:     {spFOrdEqual, spIEqual, spIEqual, spLogicalEqual}, oNotEq: {spFUnordNotEqual, spINotEqual, spINotEqual, spLogicalNotEqual},
	}[op][i]
	if r == 0 {
		panic("shade: no such operation")
	}
	return r
}

func (s *spirv) divide(t *Type, op opcode, x, y uint32) uint32 {
	bools := vector(kBool, t.Rows)
	zero := s.fill(t, 0)
	bad := s.op(spIEqual, bools, y, zero)
	if t.Kind == kUint {
		y = s.op(spSelect, t, bad, s.fill(t, 1), y)
		o := uint32(spUDiv)
		if op == oMod {
			o = spUMod
		}
		return s.op(spSelect, t, bad, zero, s.op(o, t, x, y))
	}
	// The smallest number has no counterpart above zero.
	turn := s.op(spIEqual, bools, y, s.fill(t, yes))
	y = s.op(spSelect, t, s.op(spLogicalOr, bools, bad, turn), s.fill(t, 1), y)
	if op == oMod {
		return s.op(spSRem, t, x, y) // of 1 it is 0, as wanted
	}
	q := s.op(spSelect, t, turn, s.op(spSNegate, t, x), s.op(spSDiv, t, x, y))
	return s.op(spSelect, t, bad, zero, q)
}

func (s *spirv) mod(t *Type, x, y uint32) uint32 {
	n := s.ext(exFloor, t, s.op(spFDiv, t, x, y))
	return s.op(spFSub, t, x, s.op(spFMul, t, y, n))
}

func (s *spirv) least(t *Type, op opcode, x, y uint32) uint32 {
	o := map[scalar][2]uint32{kFloat: {exNMin, exNMax}, kInt: {exSMin, exSMax}, kUint: {exUMin, exUMax}}[t.Kind]
	if op == oMin {
		return s.ext(o[0], t, x, y)
	}
	return s.ext(o[1], t, x, y)
}

// noNumber says which parts are none. Drivers may take it that there are no
// such numbers, but not that there are no such bits.
func (s *spirv) noNumber(t *Type, x uint32) uint32 {
	u := vector(kUint, t.Rows)
	b := s.op(spBitwiseAnd, u, s.op(spBitcast, u, x), s.fill(u, 0x7fffffff))
	return s.op(spUGreaterThan, vector(kBool, t.Rows), b, s.fill(u, 0x7f800000))
}

func (s *spirv) sign(t *Type, x uint32) uint32 {
	bools := vector(kBool, t.Rows)
	if t.isInt() {
		return s.least(t, oMin, s.least(t, oMax, x, s.fill(t, yes)), s.fill(t, 1))
	}
	zero := s.float(t, 0)
	low := s.op(spSelect, t, s.op(spFOrdLessThan, bools, x, zero), s.float(t, -1), zero)
	return s.op(spSelect, t, s.op(spFOrdGreaterThan, bools, x, zero), s.float(t, 1), low)
}

func (s *spirv) convert(from, to *Type, x uint32) uint32 {
	bools := vector(kBool, from.Rows)
	switch {
	case from.Kind == to.Kind:
		return x
	case from.Kind == kBool && to.Kind == kFloat:
		return s.op(spSelect, to, x, s.float(to, 1), s.float(to, 0))
	case from.Kind == kBool:
		return s.op(spSelect, to, x, s.fill(to, 1), s.fill(to, 0))
	case to.Kind == kBool && from.Kind == kFloat:
		return s.op(spFUnordNotEqual, to, x, s.float(from, 0))
	case to.Kind == kBool:
		return s.op(spINotEqual, to, x, s.fill(from, 0))
	case from.Kind == kInt && to.Kind == kFloat:
		return s.op(spConvertSToF, to, x)
	case from.Kind == kUint && to.Kind == kFloat:
		return s.op(spConvertUToF, to, x)
	case from.Kind == kFloat && to.Kind == kInt:
		// What doesn't fit isn't converted at all, since that is undefined.
		high := s.op(spFOrdGreaterEqual, bools, x, s.float(from, 1<<31))
		low := s.op(spFOrdLessThan, bools, x, s.float(from, -1<<31))
		none := s.noNumber(from, x)
		off := s.op(spLogicalOr, bools, s.op(spLogicalOr, bools, high, low), none)
		r := s.op(spConvertFToS, to, s.op(spSelect, from, off, s.float(from, 0), x))
		r = s.op(spSelect, to, high, s.fill(to, math.MaxInt32), r)
		return s.op(spSelect, to, low, s.fill(to, 1<<31), r)
	case from.Kind == kFloat:
		high := s.op(spFOrdGreaterEqual, bools, x, s.float(from, 1<<32))
		in := s.op(spLogicalAnd, bools, s.op(spFOrdGreaterThan, bools, x, s.float(from, 0)), s.op(spLogicalNot, bools, high))
		r := s.op(spConvertFToU, to, s.op(spSelect, from, in, x, s.float(from, 0)))
		return s.op(spSelect, to, high, s.fill(to, math.MaxUint32), r)
	}
	return s.op(spBitcast, to, x)
}

func (s *spirv) call(e *Call) uint32 {
	t := e.T
	switch e.Op {
	case oTexture, oFetch, oTexSize:
		return s.texture(e)
	}
	var a [3]uint32
	for i, x := range e.Args {
		a[i] = s.expr(x)
	}
	x, y, z := a[0], a[1], a[2]
	of := e.Args[0].Type()
	bools := vector(kBool, of.Rows)
	if n := map[opcode]uint32{oFloor: exFloor, oCeil: exCeil, oTrunc: exTrunc, oRound: exRoundEven, oSqrt: exSqrt, oInvSqrt: exInvSqrt,
		oSin: exSin, oCos: exCos, oTan: exTan, oAsin: exAsin, oAcos: exAcos, oAtan: exAtan, oExp: exExp, oExp2: exExp2,
		oLog: exLog, oLog2: exLog2, oCross: exCross, oLength: exLength}[e.Op]; n != 0 {
		return s.ext(n, t, append([]uint32{}, a[:len(e.Args)]...)...)
	}
	switch e.Op {
	case oAbs:
		if of.isInt() {
			return s.ext(exSAbs, t, x)
		}
		return s.ext(exFAbs, t, x)
	case oSign:
		return s.sign(t, x)
	case oMin, oMax:
		return s.least(t, e.Op, x, y)
	case oClamp:
		return s.least(t, oMin, s.least(t, oMax, x, y), z)
	case oMod:
		return s.mod(t, x, y)
	case oFract:
		return s.op(spFSub, t, x, s.ext(exFloor, t, x))
	case oMix:
		one := s.op(spFSub, t, s.float(t, 1), z)
		return s.op(spFAdd, t, s.op(spFMul, t, x, one), s.op(spFMul, t, y, z))
	case oStep:
		return s.op(spSelect, t, s.op(spFOrdLessThan, bools, y, x), s.float(t, 0), s.float(t, 1))
	case oSmooth:
		v := s.op(spFDiv, t, s.op(spFSub, t, z, x), s.op(spFSub, t, y, x))
		v = s.least(t, oMin, s.least(t, oMax, v, s.float(t, 0)), s.float(t, 1))
		w := s.op(spFSub, t, s.float(t, 3), s.op(spFMul, t, s.float(t, 2), v))
		return s.op(spFMul, t, s.op(spFMul, t, v, v), w)
	case oPow:
		zero := s.float(t, 0)
		r := s.ext(exExp2, t, s.op(spFMul, t, y, s.ext(exLog2, t, x)))
		none := s.op(spSelect, t, s.op(spFOrdGreaterThan, bools, y, zero), zero, s.fill(t, 0x7f800000))
		r = s.op(spSelect, t, s.op(spFOrdEqual, bools, x, zero), none, r)
		return s.op(spSelect, t, s.op(spFOrdEqual, bools, y, zero), s.float(t, 1), r)
	case oAtan2:
		zero := s.float(t, 0)
		both := s.op(spLogicalAnd, bools, s.op(spFOrdEqual, bools, x, zero), s.op(spFOrdEqual, bools, y, zero))
		// It isn't asked about 0 and 0, since that is undefined.
		return s.op(spSelect, t, both, zero, s.ext(exAtan2, t, x, s.op(spSelect, t, both, s.float(t, 1), y)))
	case oIsNaN:
		return s.noNumber(of, x)
	case oIsInf:
		u := vector(kUint, of.Rows)
		b := s.op(spBitwiseAnd, u, s.op(spBitcast, u, x), s.fill(u, 0x7fffffff))
		return s.op(spIEqual, t, b, s.fill(u, 0x7f800000))
	case oDx:
		return s.op(spDPdx, t, x)
	case oDy:
		return s.op(spFNegate, t, s.op(spDPdy, t, x)) // y goes down on the card
	case oSame:
		return s.op(spBitcast, t, x)
	case oDot:
		if of.Rows == 1 {
			return s.op(spFMul, t, x, y)
		}
		return s.op(spDot, t, x, y)
	case oNormalize:
		if of.Rows == 1 {
			return s.sign(t, x)
		}
		r := s.ext(exInvSqrt, floatType, s.op(spDot, floatType, x, x))
		return s.op(spFMul, t, x, s.splat(t, r))
	case oAny:
		return s.op(spAny, t, x)
	case oAll:
		return s.op(spAll, t, x)
	case oTranspose:
		return s.op(spTranspose, t, x)
	}
	panic("shade: no such function")
}

func (s *spirv) texture(e *Call) uint32 {
	tex := s.op(spLoad, samplerType, s.where[e.Args[0].(*Ref).Var])
	ivec2, zero := vector(kInt, 2), s.int(0)
	if e.Op == oTexture {
		at := s.expr(e.Args[1])
		x := s.op(spCompositeExtract, floatType, at, 0)
		y := s.op(spFSub, floatType, s.float(floatType, 1), s.op(spCompositeExtract, floatType, at, 1))
		at = s.op(spCompositeConstruct, vector(kFloat, 2), x, y)
		return s.op(spImageSampleLod, e.T, tex, at, 2, s.float(floatType, 0))
	}
	im := s.opOf(spImage, s.image(), tex)
	size := s.op(spImageQuerySizeLod, ivec2, im, zero)
	if e.Op == oTexSize {
		return size
	}
	last := s.op(spISub, ivec2, size, s.fill(ivec2, 1))
	at := s.least(ivec2, oMin, s.least(ivec2, oMax, s.expr(e.Args[1]), s.fill(ivec2, 0)), last)
	x := s.op(spCompositeExtract, intType, at, 0)
	y := s.op(spISub, intType, s.op(spCompositeExtract, intType, last, 1), s.op(spCompositeExtract, intType, at, 1))
	return s.op(spImageFetch, e.T, im, s.op(spCompositeConstruct, ivec2, x, y), 2, zero)
}
