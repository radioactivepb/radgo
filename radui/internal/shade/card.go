package shade

// What the graphics card's versions of an effect have in common.
//
// All numbers that come from outside are in one block of rows of four 32 bit
// numbers. Row 0 has the width and the height of the picture as floats, and a
// pixel's ration of work as an int (see ration.go). Each uniform begins a row,
// and each column of a matrix. A bool is 0 or not 0.
//
// The textures and their samplers are numbered in the order of [Program]
// Uniforms, from 0 on.

// Cards allow a program 16 textures and samplers at least.
const maxSamplers = 16

// maxOutput keeps what a driver has to read within bounds.
const maxOutput = 4 << 20

// rows returns where the uniforms begin in the block, and its length.
func (p *Program) rows() (at map[*Var]int, n int) {
	at, n = map[*Var]int{}, 1
	for _, v := range p.Inputs {
		if v.Type.Kind == kSampler || v.Name == "gl_FragCoord" {
			continue
		}
		at[v] = n
		n += v.Type.Cols
	}
	return at, n
}

// Block returns the numbers for the graphics card's versions, for a picture of
// w by h pixels. It appends them to b. [Limit] changes the ration, which is
// [Enough].
func (p *Program) Block(b []uint32, s *Set, w, h int) []uint32 {
	b = append(b, bits(float32(w)), bits(float32(h)), Enough, 0)
	for _, in := range p.Inputs {
		if in.Type.Kind == kSampler || in.Name == "gl_FragCoord" {
			continue
		}
		v := s.Values[in.Name]
		for c := range in.Type.Cols {
			var row [4]uint32
			for r := range in.Type.Rows {
				if i := c*in.Type.Rows + r; i < len(v) {
					row[r] = v[i]
				}
			}
			b = append(b, row[:]...)
		}
	}
	return b
}

// Samplers lists the textures by their number.
func (p *Program) Samplers() (names []string) {
	for _, v := range p.Inputs {
		if v.Type.Kind == kSampler {
			names = append(names, v.Name)
		}
	}
	return names
}

func (p *Program) checkSamplers() error {
	if n := len(p.Samplers()); n > maxSamplers {
		return &Error{1, 1, "a graphics card may not have room for its " + count(n, "texture")}
	}
	return nil
}

// derives finds the functions and loops that take the difference between
// neighbours.
type derives map[*Func]bool

func (d derives) expr(e Expr) (found bool) {
	each(e, func(e Expr) bool {
		switch e := e.(type) {
		case *Call:
			found = found || e.Op == oDx || e.Op == oDy
		case *Apply:
			found = found || d[e.F]
		}
		return !found
	})
	return found
}

func (d derives) block(b []Stmt) bool {
	for _, s := range b {
		found := false
		switch s := s.(type) {
		case *Declare:
			found = s.Init != nil && d.expr(s.Init)
		case *Assign:
			found = d.expr(s.To) || d.expr(s.X)
		case *If:
			found = d.expr(s.Cond) || d.block(s.Then) || d.block(s.Else)
		case *Loop:
			found = d.block(s.Head) || d.expr(s.Cond) || d.block(s.Body) || d.block(s.Next)
		case *Return:
			found = s.X != nil && d.expr(s.X)
		case *Perform:
			found = d[s.F]
			for _, a := range s.Args {
				found = found || d.expr(a)
			}
		}
		if found {
			return true
		}
	}
	return false
}

// element returns the number of an element that is known when compiling.
func element(e *Index) (int, bool) {
	l, ok := e.I.(*Lit)
	if !ok {
		return 0, false
	}
	t := e.X.Type()
	return min(max(int(int32(l.V[0])), 0), t.size/e.Type().size-1), true
}

// fixedValue returns the value of a variable that always has the same.
func fixedValue(v *Var) *Lit {
	if v.constant && v.place == pGlobal {
		l, _ := v.Init.(*Lit)
		return l
	}
	return nil
}

func isZero(v []uint32) bool {
	for _, b := range v {
		if b != 0 {
			return false
		}
	}
	return true
}

func finite(b uint32) bool { return b&0x7f800000 != 0x7f800000 }

// floatCounter reports whether a loop may count with a float. A card can
// round such numbers differently, or take tiny ones for zero, and then the
// loop would never end by itself.
func floatCounter(l *Loop) (found bool) {
	each(l.Cond, func(e Expr) bool {
		if r, ok := e.(*Ref); ok && r.Var.Type.Kind == kFloat {
			found = true
		}
		return !found
	})
	return found
}

const halfMost = 65504 // the largest number that 16 bits can hold

// The languages of graphics cards, numbered as in package device.
const (
	ForVulkan = 1 + iota
	ForDirect3D
	ForMetal
)

// Code returns the program in one of these languages.
func (p *Program) Code(language int) ([]byte, error) {
	var text string
	var err error
	switch language {
	case ForVulkan:
		return p.SPIRV()
	case ForDirect3D:
		text, err = p.HLSL()
	case ForMetal:
		text, err = p.Metal()
	default:
		return nil, &Error{1, 1, "this graphics card can't draw it"}
	}
	return []byte(text), err
}
