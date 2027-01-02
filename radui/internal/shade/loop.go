package shade

import "math"

// maxTurns is how often a loop may run.
const maxTurns = 1 << 16

// limit finds out how often a loop runs at most. One of the conditions that
// it goes on with has to compare a variable with a constant, and only the
// loop's last part may change the variable, by a constant each time.
func (p *parser) limit(l *Loop, start []Stmt, at token) {
	why := "its condition has to compare a variable with a constant"
	var conds []Expr
	var split func(e Expr)
	split = func(e Expr) {
		if b, ok := e.(*Binary); ok && b.Op == oAnd && b.T == boolType {
			split(b.X)
			split(b.Y)
			return
		}
		conds = append(conds, e)
	}
	split(l.Cond)
	if c, ok := l.Cond.(*Lit); ok && c.V[0] == 0 {
		return // it never runs
	}
	for _, c := range conds {
		b, ok := c.(*Binary)
		if eq, is := c.(*Equal); is && eq.Not && eq.X.Type().isScalar() {
			b, ok = &Binary{boolType, oNotEq, eq.X, eq.Y}, true
		}
		if !ok {
			continue
		}
		v, turned := counter(b.X), false
		end, isConst := b.Y.(*Lit)
		if v == nil {
			v, turned = counter(b.Y), true
			end, isConst = b.X.(*Lit)
		}
		if v == nil || !isConst || !v.Type.isScalar() {
			continue
		}
		var first *Lit
		declared := false
		for _, s := range start {
			switch s := s.(type) {
			case *Declare:
				if s.Var == v {
					first, _ = s.Init.(*Lit)
					declared = true
				}
			case *Assign:
				if r, ok := s.To.(*Ref); ok && r.Var == v {
					first, _ = s.X.(*Lit)
				}
			}
		}
		if first == nil {
			why = v.Name + " has to start with a constant"
			continue
		}
		if writes(l.Body, v) || writes(l.Head, v) {
			why = v.Name + " is changed inside the loop"
			continue
		}
		var step *Binary
		changes := 0
		for _, s := range l.Next {
			if !writes([]Stmt{s}, v) {
				continue
			}
			changes++
			if a, ok := s.(*Assign); ok {
				if x, ok := a.X.(*Binary); ok {
					if r, ok := x.X.(*Ref); ok && r.Var == v {
						step = x
					}
				}
			}
		}
		if step == nil || changes != 1 {
			why = "its last part has to change " + v.Name + " by a constant, as in i++"
			continue
		}
		by, ok := step.Y.(*Lit)
		if !ok {
			why = "its last part has to change " + v.Name + " by a constant, as in i++"
			continue
		}
		n := turns(number64(first), number64(end), number64(by), b.Op, step.Op, turned, v.Type.Kind)
		if n < 0 {
			at.fail("this loop runs more than %d times", maxTurns)
		}
		if len(conds) == 1 && declared && len(l.Head) == 0 && !leaves(l.Body) {
			l.Even = true
		}
		l.Max = n
		if r, ok := b.X.(*Ref); ok && !turned && v.Type == intType && (b.Op == oLess || b.Op == oLessEq) && step.Op == oAdd {
			end := p.newVar("", intType, pLocal)
			l.Until = &until{
				of: v, end: end, first: int32(first.V[0]), by: int32(by.V[0]),
				cond: instead(l.Cond, c, &Binary{boolType, oLess, r, &Ref{end}}), body: l.Body,
			}
			l.Until.take(l)
		}
		return
	}
	at.fail("nothing says how often this loop runs at most: %s", why)
}

// until is for a loop that counts up with an int, as most do. What is left of a
// pixel's ration is then looked at once, when the loop begins: that says at which
// number it has to end, and the turns cost nothing extra.
type until struct {
	of        *Var
	end       *Var // the number, which who writes the loop has to work out
	first, by int32
	cond      Expr   // Loop.Cond with end
	lower     []Stmt // what makes end smaller before the loop, or nil
	body      []Stmt // Loop.Body without what lower does
}

// take has end do the work of an "if (i >= n) break" at the beginning of the
// loop, where n stays the same. Many loops have one, since older kinds of GLSL
// only take constants in the condition. Each turn then compares once and not
// twice.
func (u *until) take(l *Loop) {
	if len(l.Body) == 0 {
		return
	}
	s, ok := l.Body[0].(*If)
	if !ok || len(s.Then) != 1 || len(s.Else) != 0 {
		return
	}
	if _, ok := s.Then[0].(*Break); !ok {
		return
	}
	b, ok := s.Cond.(*Binary)
	if !ok || b.Op != oLess && b.Op != oLessEq {
		return
	}
	// A comparison has the smaller one first.
	if r, ok := b.Y.(*Ref); !ok || r.Var != u.of || !steadyIn(b.X, l) {
		return
	}
	end := &Ref{u.end}
	lower := func(n Expr) Stmt { return &Assign{To: end, X: &Call{Op: oMin, T: intType, Args: []Expr{end, n}}} }
	one := &Lit{intType, []uint32{1}}
	if b.Op == oLessEq {
		u.lower = []Stmt{lower(b.X)}
	} else { // the turn with n is done too; n + 1 can be too large for an int
		u.lower = []Stmt{
			&Assign{To: end, X: &Binary{intType, oSub, end, one}}, lower(b.X),
			&Assign{To: end, X: &Binary{intType, oAdd, end, one}},
		}
	}
	u.body = l.Body[1:]
}

// steadyIn reports whether a whole number is the same in each turn, and takes
// little to work out.
func steadyIn(e Expr, l *Loop) bool {
	ok := e.Type() == intType
	each(e, func(e Expr) bool {
		switch e := e.(type) {
		case *Ref:
			ok = ok && !writes(l.Head, e.Var) && !writes(l.Body, e.Var) && !writes(l.Next, e.Var)
		case *Lit, *Unary, *Binary, *Mul, *Swizzle, *Convert:
		default:
			ok = false
		}
		return ok
	})
	return ok
}

// instead puts y in the place of x, one of the conditions that are joined
// in e.
func instead(e, x, y Expr) Expr {
	if e == x {
		return y
	}
	if b, ok := e.(*Binary); ok && b.Op == oAnd && b.T == boolType {
		return &Binary{boolType, oAnd, instead(b.X, x, y), instead(b.Y, x, y)}
	}
	return e
}

// counter returns the variable that e is, also as another kind of number.
func counter(e Expr) *Var {
	if c, ok := e.(*Convert); ok {
		e = c.X
	}
	if r, ok := e.(*Ref); ok && r.Var.place != pInput && r.Var.Type.isNumber() {
		return r.Var
	}
	return nil
}

func number64(l *Lit) float64 {
	switch l.T.Kind {
	case kFloat:
		return float64(math.Float32frombits(l.V[0]))
	case kInt:
		return float64(int32(l.V[0]))
	}
	return float64(l.V[0])
}

// turns counts how often the loop runs, or returns -1 if that is too often.
func turns(v, end, by float64, compare, step opcode, turned bool, k scalar) int {
	for n := 0; n <= maxTurns; n++ {
		a, b := v, end
		if turned {
			a, b = b, a
		}
		on := false
		switch compare {
		case oLess:
			on = a < b
		case oLessEq:
			on = a <= b
		case oEq:
			on = a == b
		case oNotEq:
			on = a != b
		}
		if !on {
			return n
		}
		switch step {
		case oAdd:
			v += by
		case oSub:
			v -= by
		case oMul:
			v *= by
		case oDiv:
			v /= by
		default:
			return -1
		}
		switch k {
		case kFloat:
			v = float64(float32(v))
		case kInt:
			if v != v || v < math.MinInt32 || v > math.MaxInt32 {
				return -1
			}
			v = math.Trunc(v)
		default:
			if v != v || v < 0 || v > math.MaxUint32 {
				return -1
			}
			v = math.Trunc(v)
		}
	}
	return -1
}

// writes reports whether statements change v.
func writes(b []Stmt, v *Var) bool {
	for _, s := range b {
		switch s := s.(type) {
		case *Assign:
			if root(s.To) == v {
				return true
			}
		case *Perform:
			if s.Dst == v || v.place == pGlobal {
				return true
			}
			for i, a := range s.Args {
				if s.F.Params[i].out && root(a) == v {
					return true
				}
			}
		case *If:
			if writes(s.Then, v) || writes(s.Else, v) {
				return true
			}
		case *Loop:
			if writes(s.Head, v) || writes(s.Body, v) || writes(s.Next, v) {
				return true
			}
		}
	}
	return false
}

// leaves reports whether statements can leave the block other than at its end.
func leaves(b []Stmt) bool {
	for _, s := range b {
		switch s := s.(type) {
		case *Break, *Continue, *Return:
			return true
		case *If:
			if leaves(s.Then) || leaves(s.Else) {
				return true
			}
		case *Loop:
			// Its own breaks stay inside.
			if returnsAnywhere(s.Body) {
				return true
			}
		}
	}
	return false
}

func returnsAnywhere(b []Stmt) bool {
	for _, s := range b {
		switch s := s.(type) {
		case *Return:
			return true
		case *If:
			if returnsAnywhere(s.Then) || returnsAnywhere(s.Else) {
				return true
			}
		case *Loop:
			if returnsAnywhere(s.Body) {
				return true
			}
		}
	}
	return false
}
