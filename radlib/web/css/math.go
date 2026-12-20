package css

import (
	"errors"
	"math"
	"strings"
)

// A Quantity is a CSS numeric value: a number (Unit ""), a percentage
// (Unit "%") or a dimension with its unit in lowercase ("px", "deg").
type Quantity struct {
	Value float64
	Unit  string
}

// String serializes q as CSSOM does: "10px", "50%", "1.5".
func (q Quantity) String() string {
	switch {
	case math.IsNaN(q.Value):
		return "NaN"
	case math.IsInf(q.Value, 1):
		return "infinity"
	case math.IsInf(q.Value, -1):
		return "-infinity"
	}
	return FormatNumber(q.Value) + q.Unit
}

// UnitKind classifies units by the quantity they measure.
type UnitKind uint8

// Unit kinds. Relative lengths (em, vw, ...) are LengthUnit too; they
// need context to convert to px.
const (
	UnknownUnit UnitKind = iota
	NumberUnit
	PercentUnit
	LengthUnit
	AngleUnit
	TimeUnit
	FrequencyUnit
	ResolutionUnit
	FlexUnit
)

// canonical holds, for every unit that converts to its kind's canonical
// unit at parse time, the factor to multiply by. Canonical units are px,
// deg, s, hz and dppx.
var canonical = map[string]struct {
	kind   UnitKind
	factor float64
}{
	"px": {LengthUnit, 1}, "cm": {LengthUnit, 96 / 2.54}, "mm": {LengthUnit, 96 / 25.4},
	"q": {LengthUnit, 96 / 101.6}, "in": {LengthUnit, 96}, "pt": {LengthUnit, 96.0 / 72},
	"pc":  {LengthUnit, 16},
	"deg": {AngleUnit, 1}, "grad": {AngleUnit, 0.9}, "rad": {AngleUnit, 180 / math.Pi},
	"turn": {AngleUnit, 360},
	"s":    {TimeUnit, 1}, "ms": {TimeUnit, 0.001},
	"hz": {FrequencyUnit, 1}, "khz": {FrequencyUnit, 1000},
	"dppx": {ResolutionUnit, 1}, "x": {ResolutionUnit, 1}, "dpi": {ResolutionUnit, 1.0 / 96},
	"dpcm": {ResolutionUnit, 2.54 / 96},
	"fr":   {FlexUnit, 1},
}

// relativeLengths are the font-, viewport- and container-relative
// length units of CSS Values 4 and 5.
var relativeLengths = map[string]bool{
	"em": true, "rem": true, "ex": true, "rex": true, "cap": true, "rcap": true,
	"ch": true, "rch": true, "ic": true, "ric": true, "lh": true, "rlh": true,
	"vw": true, "vh": true, "vi": true, "vb": true, "vmin": true, "vmax": true,
	"svw": true, "svh": true, "svi": true, "svb": true, "svmin": true, "svmax": true,
	"lvw": true, "lvh": true, "lvi": true, "lvb": true, "lvmin": true, "lvmax": true,
	"dvw": true, "dvh": true, "dvi": true, "dvb": true, "dvmin": true, "dvmax": true,
	"cqw": true, "cqh": true, "cqi": true, "cqb": true, "cqmin": true, "cqmax": true,
}

// KindOf reports the kind of a unit, ASCII case-insensitively: "px",
// "em" and "vw" are lengths, "" is a number and "%" a percentage.
func KindOf(unit string) UnitKind {
	u := strings.ToLower(unit)
	switch u {
	case "":
		return NumberUnit
	case "%":
		return PercentUnit
	}
	if c, ok := canonical[u]; ok {
		return c.kind
	}
	if relativeLengths[u] {
		return LengthUnit
	}
	return UnknownUnit
}

// Canonical converts q to its kind's canonical unit (px, deg, s, hz,
// dppx) when that needs no context. It reports false for relative
// lengths and unknown units.
func (q Quantity) Canonical() (Quantity, bool) {
	u := strings.ToLower(q.Unit)
	if u == "" || u == "%" {
		return Quantity{q.Value, u}, true
	}
	c, ok := canonical[u]
	if !ok {
		return q, false
	}
	return Quantity{q.Value * c.factor, canonicalUnit[c.kind]}, true
}

var canonicalUnit = [...]string{LengthUnit: "px", AngleUnit: "deg", TimeUnit: "s",
	FrequencyUnit: "hz", ResolutionUnit: "dppx", FlexUnit: "fr", NumberUnit: "", PercentUnit: "%"}

// calcType is the type of a calculation (CSS Values 10.7.1): exponents
// of the base types, with percent tracked separately until resolved.
type calcType [7]int8

const (
	baseLength = iota
	baseAngle
	baseTime
	baseFrequency
	baseResolution
	baseFlex
	basePercent
)

func typeOfKind(k UnitKind) (calcType, bool) {
	var t calcType
	switch k {
	case NumberUnit:
	case PercentUnit:
		t[basePercent] = 1
	case LengthUnit:
		t[baseLength] = 1
	case AngleUnit:
		t[baseAngle] = 1
	case TimeUnit:
		t[baseTime] = 1
	case FrequencyUnit:
		t[baseFrequency] = 1
	case ResolutionUnit:
		t[baseResolution] = 1
	case FlexUnit:
		t[baseFlex] = 1
	default:
		return t, false
	}
	return t, true
}

// kind reports which single kind a type is, if it is one.
func (t calcType) kind() (UnitKind, bool) {
	k, n := NumberUnit, 0
	for i, e := range t {
		switch e {
		case 0:
			continue
		case 1:
			n++
			k = [...]UnitKind{LengthUnit, AngleUnit, TimeUnit, FrequencyUnit, ResolutionUnit, FlexUnit, PercentUnit}[i]
		default:
			return 0, false
		}
	}
	if n > 1 {
		return 0, false
	}
	return k, true
}

// Errors from evaluating math functions.
var (
	// ErrMathSyntax reports a math function that does not parse.
	ErrMathSyntax = errors.New("css: invalid math function")
	// ErrMathType reports operands whose types cannot combine, such as
	// 1px + 1s.
	ErrMathType = errors.New("css: math function type mismatch")
	// ErrUnresolved reports a value that needs context the environment
	// did not provide: a relative length, a percentage without a basis,
	// or an unknown keyword.
	ErrUnresolved = errors.New("css: math function needs context to resolve")
)

// A MathEnv supplies the context a math function may need.
type MathEnv struct {
	// Percent, if set, gives the value 100% stands for, as a quantity
	// in a canonical unit ("" for a number, or "px", "deg"...).
	// Without it percentages stay percentages and cannot mix with
	// other types.
	Percent *Quantity
	// Length converts a relative length (such as 2 "em") to px. If nil
	// or it reports false, the expression is unresolved.
	Length func(v float64, unit string) (float64, bool)
	// Vars gives the values of keywords allowed in this context, such
	// as the channel keywords r, g, b and alpha of relative colors.
	Vars map[string]Quantity
}

// mathNode is a parsed calculation tree.
type mathNode struct {
	op   byte // 'q' quantity, 'k' keyword, '+' sum, '*' product, '-' negate, '/' invert, 'f' function
	q    Quantity
	name string // keyword or function name, lowercase
	args []*mathNode
}

// A Math is a parsed math function such as calc(), min() or round().
type Math struct {
	root *mathNode
	src  Value
}

// mathFuncs lists the math functions of CSS Values 4.
var mathFuncs = map[string]bool{
	"calc": true, "min": true, "max": true, "clamp": true, "round": true, "mod": true,
	"rem": true, "sin": true, "cos": true, "tan": true, "asin": true, "acos": true,
	"atan": true, "atan2": true, "pow": true, "sqrt": true, "hypot": true, "log": true,
	"exp": true, "abs": true, "sign": true,
}

// IsMathFunction reports whether v is a math function (calc() and its
// relatives), whose value [ParseMath] can compute.
func IsMathFunction(v Value) bool {
	return v.Type == Function && mathFuncs[strings.ToLower(v.Value)]
}

// ParseMath parses a math function. It checks syntax only; types are
// checked when evaluating, since keywords and percentages may depend
// on the context.
func ParseMath(v Value) (*Math, error) {
	if !IsMathFunction(v) {
		return nil, ErrMathSyntax
	}
	n, err := parseMathFunc(v, 0)
	if err != nil {
		return nil, err
	}
	return &Math{root: n, src: v}, nil
}

// String returns the math function as written.
func (m *Math) String() string { return m.src.String() }

const maxMathDepth = 64

func parseMathFunc(v Value, depth int) (*mathNode, error) {
	if depth > maxMathDepth {
		return nil, ErrMathSyntax
	}
	name := strings.ToLower(v.Value)
	args := SplitCommas(v.Children)
	n := &mathNode{op: 'f', name: name}
	if name == "round" && len(args) > 0 {
		if a := TrimWhitespace(args[0]); len(a) == 1 && a[0].Type == Ident {
			switch s := strings.ToLower(a[0].Value); s {
			case "nearest", "up", "down", "to-zero":
				n.q.Unit = s // the strategy
				args = args[1:]
			}
		}
	}
	for _, a := range args {
		c, err := parseSum(TrimWhitespace(a), depth+1)
		if err != nil {
			return nil, err
		}
		n.args = append(n.args, c)
	}
	min, max := 1, 1
	switch name {
	case "min", "max", "hypot":
		max = 1 << 30
	case "clamp":
		min, max = 3, 3
	case "round", "log":
		max = 2
	case "mod", "rem", "atan2", "pow":
		min, max = 2, 2
	}
	if len(n.args) < min || len(n.args) > max {
		return nil, ErrMathSyntax
	}
	if name == "calc" {
		return n.args[0], nil
	}
	return n, nil
}

// parseSum parses <calc-sum>: products joined by + and -, which need
// whitespace on both sides.
func parseSum(vs []Value, depth int) (*mathNode, error) {
	if len(vs) == 0 {
		return nil, ErrMathSyntax
	}
	var terms []*mathNode
	start := 0
	neg := false
	for i := 0; i <= len(vs); i++ {
		if i < len(vs) && !((vs[i].IsDelim('+') || vs[i].IsDelim('-')) && i > 0) {
			continue
		}
		if i < len(vs) {
			// An operator must have whitespace on both sides.
			if vs[i-1].Type != Whitespace || i+1 >= len(vs) || vs[i+1].Type != Whitespace {
				continue
			}
		}
		t, err := parseProduct(TrimWhitespace(vs[start:i]), depth)
		if err != nil {
			return nil, err
		}
		if neg {
			t = &mathNode{op: '-', args: []*mathNode{t}}
		}
		terms = append(terms, t)
		if i < len(vs) {
			neg = vs[i].IsDelim('-')
			start = i + 1
		}
	}
	if len(terms) == 1 {
		return terms[0], nil
	}
	return &mathNode{op: '+', args: terms}, nil
}

func parseProduct(vs []Value, depth int) (*mathNode, error) {
	if len(vs) == 0 {
		return nil, ErrMathSyntax
	}
	var factors []*mathNode
	invert := false
	expectValue := true
	for i := 0; i < len(vs); i++ {
		v := vs[i]
		if v.Type == Whitespace {
			continue
		}
		if !expectValue {
			if v.IsDelim('*') || v.IsDelim('/') {
				invert = v.IsDelim('/')
				expectValue = true
				continue
			}
			return nil, ErrMathSyntax
		}
		f, err := parseMathValue(v, depth)
		if err != nil {
			return nil, err
		}
		if invert {
			f = &mathNode{op: '/', args: []*mathNode{f}}
		}
		factors = append(factors, f)
		expectValue = false
	}
	if expectValue {
		return nil, ErrMathSyntax
	}
	if len(factors) == 1 {
		return factors[0], nil
	}
	return &mathNode{op: '*', args: factors}, nil
}

func parseMathValue(v Value, depth int) (*mathNode, error) {
	switch v.Type {
	case Number:
		return &mathNode{op: 'q', q: Quantity{v.Num, ""}}, nil
	case Percentage:
		return &mathNode{op: 'q', q: Quantity{v.Num, "%"}}, nil
	case Dimension:
		u := strings.ToLower(v.Unit)
		if KindOf(u) == UnknownUnit {
			return nil, ErrMathSyntax
		}
		return &mathNode{op: 'q', q: Quantity{v.Num, u}}, nil
	case Ident:
		return &mathNode{op: 'k', name: strings.ToLower(v.Value)}, nil
	case LeftParen:
		if depth > maxMathDepth {
			return nil, ErrMathSyntax
		}
		return parseSum(TrimWhitespace(v.Children), depth+1)
	case Function:
		if IsMathFunction(v) {
			return parseMathFunc(v, depth+1)
		}
	}
	return nil, ErrMathSyntax
}

// typed is an evaluated value with its type.
type typed struct {
	v float64
	t calcType
}

// Eval computes the value of m. The result is in a canonical unit (px,
// deg, s, hz, dppx, fr, % or a plain number). It fails with
// [ErrUnresolved] when m needs context env does not give, and with
// [ErrMathType] when its types do not combine.
func (m *Math) Eval(env *MathEnv) (Quantity, error) {
	if env == nil {
		env = &MathEnv{}
	}
	r, err := evalMath(m.root, env)
	if err != nil {
		return Quantity{}, err
	}
	k, ok := r.t.kind()
	if !ok {
		return Quantity{}, ErrMathType
	}
	return Quantity{r.v, canonicalUnit[k]}, nil
}

func evalMath(n *mathNode, env *MathEnv) (typed, error) {
	switch n.op {
	case 'q':
		return evalQuantity(n.q, env)
	case 'k':
		switch n.name {
		case "e":
			return typed{v: math.E}, nil
		case "pi":
			return typed{v: math.Pi}, nil
		case "infinity":
			return typed{v: math.Inf(1)}, nil
		case "-infinity":
			return typed{v: math.Inf(-1)}, nil
		case "nan":
			return typed{v: math.NaN()}, nil
		}
		if q, ok := env.Vars[n.name]; ok {
			return evalQuantity(q, env)
		}
		return typed{}, ErrUnresolved
	case '-':
		r, err := evalMath(n.args[0], env)
		r.v = -r.v
		return r, err
	case '/':
		r, err := evalMath(n.args[0], env)
		r.v = 1 / r.v
		for i := range r.t {
			r.t[i] = -r.t[i]
		}
		return r, err
	case '+':
		var sum typed
		for i, a := range n.args {
			r, err := evalMath(a, env)
			if err != nil {
				return typed{}, err
			}
			if i == 0 {
				sum = r
				continue
			}
			if r.t != sum.t {
				return typed{}, ErrMathType
			}
			sum.v += r.v
		}
		return sum, nil
	case '*':
		prod := typed{v: 1}
		for _, a := range n.args {
			r, err := evalMath(a, env)
			if err != nil {
				return typed{}, err
			}
			prod.v *= r.v
			for i := range prod.t {
				prod.t[i] += r.t[i]
			}
		}
		return prod, nil
	}
	return evalFunc(n, env)
}

func evalQuantity(q Quantity, env *MathEnv) (typed, error) {
	switch {
	case q.Unit == "%":
		if env.Percent != nil {
			b := *env.Percent
			t, _ := typeOfKind(KindOf(b.Unit))
			return typed{q.Value / 100 * b.Value, t}, nil
		}
		return typed{q.Value, calcType{basePercent: 1}}, nil
	case relativeLengths[q.Unit]:
		if env.Length == nil {
			return typed{}, ErrUnresolved
		}
		px, ok := env.Length(q.Value, q.Unit)
		if !ok {
			return typed{}, ErrUnresolved
		}
		return typed{px, calcType{baseLength: 1}}, nil
	}
	c, ok := q.Canonical()
	if !ok {
		return typed{}, ErrMathType
	}
	t, _ := typeOfKind(KindOf(c.Unit))
	return typed{c.Value, t}, nil
}

func evalFunc(n *mathNode, env *MathEnv) (typed, error) {
	args := make([]typed, len(n.args))
	for i, a := range n.args {
		r, err := evalMath(a, env)
		if err != nil {
			return typed{}, err
		}
		args[i] = r
	}
	same := func() error {
		for _, a := range args[1:] {
			if a.t != args[0].t {
				return ErrMathType
			}
		}
		return nil
	}
	number := func() error {
		for _, a := range args {
			if a.t != (calcType{}) {
				return ErrMathType
			}
		}
		return nil
	}
	a := args[0]
	switch n.name {
	case "min", "max":
		if err := same(); err != nil {
			return typed{}, err
		}
		r := a
		for _, b := range args[1:] {
			switch {
			case math.IsNaN(b.v) || math.IsNaN(r.v):
				r.v = math.NaN()
			case n.name == "min" && b.v < r.v, n.name == "max" && b.v > r.v:
				r.v = b.v
			}
		}
		return r, nil
	case "clamp":
		if err := same(); err != nil {
			return typed{}, err
		}
		lo, v, hi := args[0].v, args[1].v, args[2].v
		if math.IsNaN(lo) || math.IsNaN(v) || math.IsNaN(hi) {
			return typed{math.NaN(), a.t}, nil
		}
		return typed{math.Max(lo, math.Min(v, hi)), a.t}, nil
	case "round":
		b := typed{v: 1, t: a.t}
		if len(args) == 2 {
			b = args[1]
			if b.t != a.t {
				return typed{}, ErrMathType
			}
		} else if a.t != (calcType{}) {
			return typed{}, ErrMathSyntax
		}
		return typed{roundStep(n.q.Unit, a.v, b.v), a.t}, nil
	case "mod", "rem":
		if err := same(); err != nil {
			return typed{}, err
		}
		return typed{modulus(n.name == "mod", a.v, args[1].v), a.t}, nil
	case "sin", "cos", "tan":
		x := a.v
		switch k, _ := a.t.kind(); k {
		case AngleUnit:
			x = x * math.Pi / 180
		case NumberUnit:
		default:
			return typed{}, ErrMathType
		}
		switch n.name {
		case "sin":
			return typed{v: math.Sin(x)}, nil
		case "cos":
			return typed{v: math.Cos(x)}, nil
		}
		return typed{v: math.Tan(x)}, nil
	case "asin", "acos", "atan":
		if err := number(); err != nil {
			return typed{}, err
		}
		var r float64
		switch n.name {
		case "asin":
			r = math.Asin(a.v)
		case "acos":
			r = math.Acos(a.v)
		default:
			r = math.Atan(a.v)
		}
		return typed{r * 180 / math.Pi, calcType{baseAngle: 1}}, nil
	case "atan2":
		if err := same(); err != nil {
			return typed{}, err
		}
		return typed{math.Atan2(a.v, args[1].v) * 180 / math.Pi, calcType{baseAngle: 1}}, nil
	case "pow":
		if err := number(); err != nil {
			return typed{}, err
		}
		return typed{v: math.Pow(a.v, args[1].v)}, nil
	case "sqrt":
		if err := number(); err != nil {
			return typed{}, err
		}
		return typed{v: math.Sqrt(a.v)}, nil
	case "hypot":
		if err := same(); err != nil {
			return typed{}, err
		}
		s := 0.0
		for _, x := range args {
			s = math.Hypot(s, x.v)
		}
		return typed{s, a.t}, nil
	case "log":
		if err := number(); err != nil {
			return typed{}, err
		}
		if len(args) == 2 {
			return typed{v: math.Log(a.v) / math.Log(args[1].v)}, nil
		}
		return typed{v: math.Log(a.v)}, nil
	case "exp":
		if err := number(); err != nil {
			return typed{}, err
		}
		return typed{v: math.Exp(a.v)}, nil
	case "abs":
		return typed{math.Abs(a.v), a.t}, nil
	case "sign":
		switch {
		case math.IsNaN(a.v):
			return typed{v: math.NaN()}, nil
		case a.v > 0:
			return typed{v: 1}, nil
		case a.v < 0:
			return typed{v: -1}, nil
		}
		return typed{v: a.v}, nil // keeps 0⁻ and 0⁺
	}
	return typed{}, ErrMathSyntax
}

// roundStep implements round() (CSS Values 10.3), including its rules
// for infinities and zero steps.
func roundStep(strategy string, a, b float64) float64 {
	switch {
	case math.IsNaN(a) || math.IsNaN(b) || b == 0:
		return math.NaN()
	case math.IsInf(a, 0) && math.IsInf(b, 0):
		return math.NaN()
	case math.IsInf(a, 0):
		return a
	case math.IsInf(b, 0):
		switch strategy {
		case "up":
			if a > 0 {
				return math.Inf(1)
			}
			return math.Copysign(0, a)
		case "down":
			if a < 0 {
				return math.Inf(-1)
			}
			return math.Copysign(0, a)
		}
		return math.Copysign(0, a)
	}
	b = math.Abs(b)
	q := a / b
	if q == math.Trunc(q) {
		return a
	}
	lo, hi := math.Floor(q)*b, math.Ceil(q)*b
	var r float64
	switch strategy {
	case "up":
		r = hi
	case "down":
		r = lo
	case "to-zero":
		if math.Abs(lo) < math.Abs(hi) {
			r = lo
		} else {
			r = hi
		}
	default:
		if a-lo < hi-a {
			r = lo
		} else {
			r = hi
		}
	}
	if r == 0 {
		return math.Copysign(0, a)
	}
	return r
}

// modulus implements mod() (result takes B's sign) and rem() (result
// takes A's sign).
func modulus(isMod bool, a, b float64) float64 {
	switch {
	case math.IsNaN(a) || math.IsNaN(b) || b == 0 || math.IsInf(a, 0):
		return math.NaN()
	case math.IsInf(b, 0):
		if isMod && (a < 0) != (b < 0) && a != 0 {
			return math.NaN()
		}
		return a
	}
	r := math.Mod(a, b) // sign of a
	if isMod && r != 0 && (r < 0) != (b < 0) {
		r += b
	}
	return r
}

// Serialize returns the specified form of m (CSS Values 10.12): the
// calculation simplified (constants folded, like units combined, and
// operands sorted: numbers, percentages, dimensions by unit, then the
// rest) and wrapped in calc() unless it is a single math function.
func (m *Math) Serialize() string {
	n := simplify(m.root)
	var b strings.Builder
	switch n.op {
	case 'f':
		writeMath(&b, n, false)
	default:
		b.WriteString("calc(")
		writeMath(&b, n, false)
		b.WriteByte(')')
	}
	return b.String()
}

func isNum(n *mathNode) bool { return n.op == 'q' && n.q.Unit == "" }

// simplify folds constants in a copy of n.
func simplify(n *mathNode) *mathNode {
	switch n.op {
	case 'q':
		return n
	case 'k':
		switch n.name {
		case "e":
			return &mathNode{op: 'q', q: Quantity{math.E, ""}}
		case "pi":
			return &mathNode{op: 'q', q: Quantity{math.Pi, ""}}
		}
		return n
	case '-':
		a := simplify(n.args[0])
		if a.op == 'q' {
			return &mathNode{op: 'q', q: Quantity{-a.q.Value, a.q.Unit}}
		}
		if a.op == '-' {
			return a.args[0]
		}
		return &mathNode{op: '-', args: []*mathNode{a}}
	case '/':
		a := simplify(n.args[0])
		if isNum(a) {
			return &mathNode{op: 'q', q: Quantity{1 / a.q.Value, ""}}
		}
		if a.op == '/' {
			return a.args[0]
		}
		return &mathNode{op: '/', args: []*mathNode{a}}
	case '+', '*':
		var kids []*mathNode
		for _, a := range n.args {
			s := simplify(a)
			if s.op == n.op {
				kids = append(kids, s.args...)
			} else {
				kids = append(kids, s)
			}
		}
		var out []*mathNode
		if n.op == '+' {
			// Combine leaves with the same unit.
			for _, k := range kids {
				merged := false
				if k.op == 'q' {
					for _, o := range out {
						if o.op == 'q' && o.q.Unit == k.q.Unit {
							o.q.Value += k.q.Value
							merged = true
							break
						}
					}
				}
				if !merged {
					if k.op == 'q' {
						k = &mathNode{op: 'q', q: k.q}
					}
					out = append(out, k)
				}
			}
		} else {
			prod, haveNum := 1.0, false
			for _, k := range kids {
				if isNum(k) {
					prod *= k.q.Value
					haveNum = true
					continue
				}
				out = append(out, k)
			}
			if haveNum {
				// A number times a single dimension folds into it.
				if len(out) == 1 && out[0].op == 'q' {
					return &mathNode{op: 'q', q: Quantity{out[0].q.Value * prod, out[0].q.Unit}}
				}
				if prod != 1 || len(out) == 0 {
					out = append(out, &mathNode{op: 'q', q: Quantity{prod, ""}})
				}
			}
		}
		if len(out) == 1 {
			return out[0]
		}
		sortMath(out)
		return &mathNode{op: n.op, args: out}
	case 'f':
		c := &mathNode{op: 'f', name: n.name, q: n.q}
		for _, a := range n.args {
			c.args = append(c.args, simplify(a))
		}
		return c
	}
	return n
}

// sortMath orders sum and product operands as CSS Values 10.12 sorts
// them: numbers, percentages, dimensions by unit, then everything else
// in its original order.
func sortMath(kids []*mathNode) {
	rank := func(n *mathNode) (int, string) {
		if n.op != 'q' {
			return 3, ""
		}
		switch n.q.Unit {
		case "":
			return 0, ""
		case "%":
			return 1, ""
		}
		return 2, n.q.Unit
	}
	for i := 1; i < len(kids); i++ {
		for j := i; j > 0; j-- {
			ra, ua := rank(kids[j-1])
			rb, ub := rank(kids[j])
			if ra < rb || (ra == rb && ua <= ub) {
				break
			}
			kids[j-1], kids[j] = kids[j], kids[j-1]
		}
	}
}

// writeDivisor writes the operand of an Invert node. A product there
// needs parentheses: "a / (b * c)" is not "a / b * c" (CSS Values 4
// 10.12 parenthesizes nested Product nodes).
func writeDivisor(b *strings.Builder, n *mathNode) {
	if n.op == '*' {
		b.WriteByte('(')
		writeMath(b, n, true)
		b.WriteByte(')')
		return
	}
	writeMath(b, n, true)
}

// writeQuantity writes q. A non-finite dimension or percentage keeps its
// unit as "infinity * 1px" (CSS Values 4 10.13), in parentheses when
// nested; [Quantity.String] alone would drop the unit and change the
// value's type.
func writeQuantity(b *strings.Builder, q Quantity, nested bool) {
	if q.Unit == "" || !math.IsInf(q.Value, 0) && !math.IsNaN(q.Value) {
		b.WriteString(q.String())
		return
	}
	if nested {
		b.WriteByte('(')
	}
	b.WriteString(Quantity{q.Value, ""}.String())
	b.WriteString(" * 1")
	b.WriteString(q.Unit)
	if nested {
		b.WriteByte(')')
	}
}

func writeMath(b *strings.Builder, n *mathNode, nested bool) {
	switch n.op {
	case 'q':
		writeQuantity(b, n.q, nested)
	case 'k':
		b.WriteString(n.name)
	case '-':
		b.WriteString("(-1 * ")
		writeMath(b, n.args[0], true)
		b.WriteByte(')')
	case '/':
		b.WriteString("(1 / ")
		writeDivisor(b, n.args[0])
		b.WriteByte(')')
	case '+':
		if nested {
			b.WriteByte('(')
		}
		for i, a := range n.args {
			switch {
			case i == 0:
				writeMath(b, a, true)
			case a.op == '-':
				b.WriteString(" - ")
				writeMath(b, a.args[0], true)
			case a.op == 'q' && a.q.Value < 0:
				b.WriteString(" - ")
				writeQuantity(b, Quantity{-a.q.Value, a.q.Unit}, true)
			default:
				b.WriteString(" + ")
				writeMath(b, a, true)
			}
		}
		if nested {
			b.WriteByte(')')
		}
	case '*':
		for i, a := range n.args {
			switch {
			case i == 0:
				writeMath(b, a, true)
			case a.op == '/':
				b.WriteString(" / ")
				writeDivisor(b, a.args[0])
			default:
				b.WriteString(" * ")
				writeMath(b, a, true)
			}
		}
	case 'f':
		b.WriteString(n.name)
		b.WriteByte('(')
		if n.name == "round" && n.q.Unit != "" && n.q.Unit != "nearest" {
			b.WriteString(n.q.Unit)
			b.WriteString(", ")
		}
		for i, a := range n.args {
			if i > 0 {
				b.WriteString(", ")
			}
			writeMath(b, a, false)
		}
		b.WriteByte(')')
	}
}
