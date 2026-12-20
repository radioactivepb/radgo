package media

import (
	"strings"

	"git.radon.win/radon/radlib-go/v2/web/css"
)

// A List is a media query list: "screen and (min-width: 40em), print".
// It matches when any of its queries does, and an empty list matches
// everything.
type List []*Query

// A Query is one media query: an optional media type and an optional
// condition.
type Query struct {
	// Not negates the whole query ("not screen and (color)"); Only is
	// the legacy "only" prefix, which changes nothing.
	Not, Only bool
	// Type is the lowercase media type, or "" when the query is a bare
	// condition ("(color)" means "all and (color)").
	Type string
	// Cond is the condition after the type, or the whole query; nil if
	// there is none.
	Cond *Condition
	// Invalid marks a query that failed to parse; it serializes as
	// "not all" and never matches.
	Invalid bool
}

// CondKind tells the kinds of [Condition] apart.
type CondKind uint8

// Condition kinds.
const (
	FeatureCond CondKind = iota // (feature)
	NotCond                     // not (x)
	AndCond                     // (x) and (y) ...
	OrCond                      // (x) or (y) ...
	ParensCond                  // ((x) or (y)): a condition in parentheses
	UnknownCond                 // anything else in parentheses or a function: evaluates to unknown
)

// A Condition is a media condition tree.
type Condition struct {
	Kind CondKind
	// Feature is set for FeatureCond.
	Feature *Feature
	// Children are the operands of NotCond (one), AndCond and OrCond
	// (two or more) and ParensCond (one).
	Children []*Condition
	// Raw is the original block or function of an UnknownCond (or of a
	// FeatureCond), kept for serialization and for [Env.Custom].
	Raw css.Value
}

// Op is a range comparison operator.
type Op uint8

// Range operators.
const (
	NoOp Op = iota
	Eq      // =
	Lt      // <
	Le      // <=
	Gt      // >
	Ge      // >=
)

var opText = [...]string{"", "=", "<", "<=", ">", ">="}

// String returns the operator as written, such as "<=".
func (o Op) String() string { return opText[o] }

// FeatureForm is the syntax a media feature was written in.
type FeatureForm uint8

// Media feature forms.
const (
	Boolean FeatureForm = iota // (color)
	Plain                      // (min-width: 40em)
	Range                      // (40em <= width < 60em)
)

// A Feature is a media feature test, such as (min-width: 40em) or
// (400px < width <= 800px).
type Feature struct {
	Form FeatureForm
	// Name is the lowercase feature name without a min-/max- prefix;
	// Prefix is "min", "max" or "".
	Name, Prefix string
	// Value is the value of a Plain feature. In the Range form, Left
	// and LeftOp hold "value op" before the name and RightOp and Right
	// "op value" after it; either side may be absent.
	Value           *Value
	Left, Right     *Value
	LeftOp, RightOp Op
}

// ValueKind tells the kinds of [Value] apart.
type ValueKind uint8

// Value kinds.
const (
	Number    ValueKind = iota // 8, 1.5
	Dimension                  // 40em, 2dppx
	Ratio                      // 16 / 9 (or a single number for a ratio feature)
	Ident                      // landscape, infinite
	MathValue                  // calc(...)
)

// A Value is a media feature value.
type Value struct {
	Kind ValueKind
	// Num is the number or the dimension's value; for a Ratio, Num and
	// Den are its terms.
	Num, Den float64
	// Unit is a dimension's lowercase unit, Ident a lowercase keyword.
	Unit, Ident string
	// Math is a math function's parse.
	Math *css.Math
	// Integer reports whether a Number was written as an integer.
	Integer bool
}

// Parse parses a media query list from text, as found in @media,
// <link media> or matchMedia(). Queries that do not parse become "not
// all" without affecting the others, so Parse never fails.
func Parse(s string) List {
	return ParseValues(css.ParseComponentValues(s))
}

// ParseValues parses a media query list from component values, such as
// an @media rule's prelude.
func ParseValues(vs []css.Value) List {
	vs = css.TrimWhitespace(vs)
	if len(vs) == 0 {
		return List{}
	}
	var l List
	for _, g := range css.SplitCommas(vs) {
		q, ok := parseQuery(css.TrimWhitespace(g))
		if !ok {
			q = &Query{Invalid: true}
		}
		l = append(l, q)
	}
	return l
}

// NotAll is the query an invalid query is replaced with.
func notAll() *Query { return &Query{Invalid: true} }

func nonWS(vs []css.Value) []css.Value {
	out := make([]css.Value, 0, len(vs))
	for _, v := range vs {
		if v.Type != css.Whitespace {
			out = append(out, v)
		}
	}
	return out
}

func isKeyword(v css.Value, kw string) bool {
	return v.Type == css.Ident && asciiEqualFold(v.Value, kw)
}

func parseQuery(vs []css.Value) (*Query, bool) {
	ts := nonWS(vs)
	if len(ts) == 0 {
		return nil, false
	}
	q := &Query{}
	i := 0
	if ts[0].Type == css.Ident {
		switch {
		case isKeyword(ts[0], "not") && len(ts) > 1 && ts[1].Type == css.Ident:
			q.Not = true
			i = 1
		case isKeyword(ts[0], "only"):
			if len(ts) < 2 || ts[1].Type != css.Ident {
				return nil, false
			}
			q.Only = true
			i = 1
		case isKeyword(ts[0], "not"):
			// <media-not>: a condition.
			c, ok := parseCondition(ts, true, 0)
			if !ok {
				return nil, false
			}
			q.Cond = c
			return q, true
		}
		t := asciiLower(ts[i].Value)
		switch t {
		case "not", "and", "or", "only", "layer":
			return nil, false
		}
		q.Type = t
		i++
		if i == len(ts) {
			return q, true
		}
		if !isKeyword(ts[i], "and") || i+1 == len(ts) {
			return nil, false
		}
		c, ok := parseCondition(ts[i+1:], false, 0)
		if !ok {
			return nil, false
		}
		q.Cond = c
		return q, true
	}
	c, ok := parseCondition(ts, true, 0)
	if !ok {
		return nil, false
	}
	q.Cond = c
	return q, true
}

const maxDepth = 64

// parseCondition parses a media condition from non-whitespace values.
func parseCondition(ts []css.Value, allowOr bool, depth int) (*Condition, bool) {
	if len(ts) == 0 || depth > maxDepth {
		return nil, false
	}
	if isKeyword(ts[0], "not") {
		if len(ts) != 2 {
			return nil, false
		}
		c, ok := parseInParens(ts[1], depth)
		if !ok {
			return nil, false
		}
		return &Condition{Kind: NotCond, Children: []*Condition{c}}, true
	}
	first, ok := parseInParens(ts[0], depth)
	if !ok {
		return nil, false
	}
	if len(ts) == 1 {
		return first, true
	}
	if len(ts)%2 == 0 {
		return nil, false
	}
	var kind CondKind
	switch {
	case isKeyword(ts[1], "and"):
		kind = AndCond
	case isKeyword(ts[1], "or") && allowOr:
		kind = OrCond
	default:
		return nil, false
	}
	word := "and"
	if kind == OrCond {
		word = "or"
	}
	c := &Condition{Kind: kind, Children: []*Condition{first}}
	for i := 1; i < len(ts); i += 2 {
		if !isKeyword(ts[i], word) {
			return nil, false
		}
		x, ok := parseInParens(ts[i+1], depth)
		if !ok {
			return nil, false
		}
		c.Children = append(c.Children, x)
	}
	return c, true
}

// parseInParens parses <media-in-parens>: a parenthesized condition or
// feature, or <general-enclosed> (unknown).
func parseInParens(v css.Value, depth int) (*Condition, bool) {
	switch v.Type {
	case css.Function:
		return &Condition{Kind: UnknownCond, Raw: v}, true
	case css.LeftParen:
	default:
		return nil, false
	}
	inner := nonWS(v.Children)
	if len(inner) > 0 && (inner[0].Type == css.LeftParen || isKeyword(inner[0], "not")) {
		if c, ok := parseCondition(inner, true, depth+1); ok {
			return &Condition{Kind: ParensCond, Children: []*Condition{c}, Raw: v}, true
		}
	}
	if f, ok := parseFeature(v.Children); ok {
		return &Condition{Kind: FeatureCond, Feature: f, Raw: v}, true
	}
	return &Condition{Kind: UnknownCond, Raw: v}, true
}

// featureType is the value type of a media feature.
type featureType uint8

const (
	lengthType featureType = iota
	ratioType
	resolutionType
	integerType
	numberType
	discreteType
)

type featureDef struct {
	typ      featureType
	keywords []string // discrete values
}

var features = map[string]featureDef{
	"width":                        {typ: lengthType},
	"height":                       {typ: lengthType},
	"device-width":                 {typ: lengthType},
	"device-height":                {typ: lengthType},
	"aspect-ratio":                 {typ: ratioType},
	"device-aspect-ratio":          {typ: ratioType},
	"resolution":                   {typ: resolutionType},
	"-webkit-device-pixel-ratio":   {typ: numberType},
	"color":                        {typ: integerType},
	"color-index":                  {typ: integerType},
	"monochrome":                   {typ: integerType},
	"horizontal-viewport-segments": {typ: integerType},
	"vertical-viewport-segments":   {typ: integerType},
	"orientation":                  {discreteType, []string{"portrait", "landscape"}},
	"scan":                         {discreteType, []string{"interlace", "progressive"}},
	"grid":                         {discreteType, nil}, // <mq-boolean>: 0 or 1
	"update":                       {discreteType, []string{"none", "slow", "fast"}},
	"overflow-block":               {discreteType, []string{"none", "scroll", "paged"}},
	"overflow-inline":              {discreteType, []string{"none", "scroll"}},
	"color-gamut":                  {discreteType, []string{"srgb", "p3", "rec2020"}},
	"pointer":                      {discreteType, []string{"none", "coarse", "fine"}},
	"any-pointer":                  {discreteType, []string{"none", "coarse", "fine"}},
	"hover":                        {discreteType, []string{"none", "hover"}},
	"any-hover":                    {discreteType, []string{"none", "hover"}},
	"dynamic-range":                {discreteType, []string{"standard", "high"}},
	"video-dynamic-range":          {discreteType, []string{"standard", "high"}},
	"prefers-reduced-motion":       {discreteType, []string{"no-preference", "reduce"}},
	"prefers-reduced-transparency": {discreteType, []string{"no-preference", "reduce"}},
	"prefers-reduced-data":         {discreteType, []string{"no-preference", "reduce"}},
	"prefers-contrast":             {discreteType, []string{"no-preference", "less", "more", "custom"}},
	"prefers-color-scheme":         {discreteType, []string{"light", "dark"}},
	"forced-colors":                {discreteType, []string{"none", "active"}},
	"inverted-colors":              {discreteType, []string{"none", "inverted"}},
	"scripting":                    {discreteType, []string{"none", "initial-only", "enabled"}},
	"display-mode":                 {discreteType, []string{"fullscreen", "standalone", "minimal-ui", "browser", "picture-in-picture"}},
	"environment-blending":         {discreteType, []string{"opaque", "additive", "subtractive"}},
	"nav-controls":                 {discreteType, []string{"none", "back"}},
	"device-posture":               {discreteType, []string{"continuous", "folded"}},
	// WebKit legacy, still in Chrome and Safari: always 1.
	"-webkit-transform-3d": {typ: integerType},
}

// splitName splits "min-width" into ("min", "width") when width is a
// range feature.
func splitName(name string) (prefix, base string, def featureDef, ok bool) {
	name = asciiLower(name)
	if d, ok := features[name]; ok {
		return "", name, d, true
	}
	for _, p := range [...]string{"min-", "max-", "-webkit-min-", "-webkit-max-"} {
		if strings.HasPrefix(name, p) {
			base := name[len(p):]
			if p[0] == '-' {
				base = "-webkit-" + base
			}
			d, ok := features[base]
			if ok && d.typ != discreteType {
				return strings.TrimPrefix(p, "-webkit-")[:3], base, d, true
			}
		}
	}
	return "", "", featureDef{}, false
}

// parseFeature parses the inside of a parenthesized media feature.
func parseFeature(raw []css.Value) (*Feature, bool) {
	ts := nonWS(raw)
	if len(ts) == 0 {
		return nil, false
	}
	// (name)
	if len(ts) == 1 && ts[0].Type == css.Ident {
		name := asciiLower(ts[0].Value)
		if _, ok := features[name]; !ok {
			return nil, false
		}
		return &Feature{Form: Boolean, Name: name}, true
	}
	// (name: value)
	if ts[0].Type == css.Ident && ts[1].Type == css.Colon {
		prefix, name, def, ok := splitName(ts[0].Value)
		if !ok {
			return nil, false
		}
		v, ok := parseValue(ts[2:], def)
		if !ok {
			return nil, false
		}
		if prefix != "" && v.Kind == Ident {
			return nil, false // (min-resolution: infinite) is fine below
		}
		return &Feature{Form: Plain, Name: name, Prefix: prefix, Value: v}, true
	}
	return parseRange(raw)
}

// parseRange parses the range forms: "name op value", "value op name"
// and "value op name op value".
func parseRange(raw []css.Value) (*Feature, bool) {
	type item struct {
		op   Op
		vals []css.Value
	}
	var items []item
	var cur []css.Value
	flush := func() {
		if len(cur) > 0 {
			items = append(items, item{vals: cur})
			cur = nil
		}
	}
	for i := 0; i < len(raw); i++ {
		v := raw[i]
		if v.Type == css.Delim && (v.Value == "<" || v.Value == ">" || v.Value == "=") {
			flush()
			var op Op
			eq := i+1 < len(raw) && raw[i+1].IsDelim('=')
			switch v.Value {
			case "<":
				op = Lt
				if eq {
					op, i = Le, i+1
				}
			case ">":
				op = Gt
				if eq {
					op, i = Ge, i+1
				}
			default:
				op = Eq
			}
			items = append(items, item{op: op})
			continue
		}
		if v.Type != css.Whitespace {
			cur = append(cur, v)
		}
	}
	flush()
	isName := func(it item) (string, featureDef, bool) {
		if it.op != NoOp || len(it.vals) != 1 || it.vals[0].Type != css.Ident {
			return "", featureDef{}, false
		}
		name := asciiLower(it.vals[0].Value)
		def, ok := features[name]
		return name, def, ok && def.typ != discreteType
	}
	isVal := func(it item) bool { return it.op == NoOp }
	f := &Feature{Form: Range}
	switch len(items) {
	case 3:
		if items[1].op == NoOp || !isVal(items[0]) || !isVal(items[2]) {
			return nil, false
		}
		if name, def, ok := isName(items[0]); ok {
			v, ok := parseValue(items[2].vals, def)
			if !ok || v.Kind == Ident && v.Ident != "infinite" {
				return nil, false
			}
			f.Name, f.RightOp, f.Right = name, items[1].op, v
			return f, true
		}
		if name, def, ok := isName(items[2]); ok {
			v, ok := parseValue(items[0].vals, def)
			if !ok || v.Kind == Ident && v.Ident != "infinite" {
				return nil, false
			}
			f.Name, f.LeftOp, f.Left = name, items[1].op, v
			return f, true
		}
	case 5:
		name, def, ok := isName(items[2])
		if !ok || !isVal(items[0]) || !isVal(items[4]) {
			return nil, false
		}
		a, b := items[1].op, items[3].op
		lt := (a == Lt || a == Le) && (b == Lt || b == Le)
		gt := (a == Gt || a == Ge) && (b == Gt || b == Ge)
		if !lt && !gt {
			return nil, false
		}
		l, ok1 := parseValue(items[0].vals, def)
		r, ok2 := parseValue(items[4].vals, def)
		if !ok1 || !ok2 {
			return nil, false
		}
		f.Name, f.Left, f.LeftOp, f.RightOp, f.Right = name, l, a, b, r
		return f, true
	}
	return nil, false
}

// parseValue parses a feature value (non-whitespace values) for def.
func parseValue(ts []css.Value, def featureDef) (*Value, bool) {
	if def.typ == ratioType && len(ts) == 3 && ts[1].IsDelim('/') {
		a, ok1 := ratioTerm(ts[0])
		b, ok2 := ratioTerm(ts[2])
		if !ok1 || !ok2 {
			return nil, false
		}
		return &Value{Kind: Ratio, Num: a, Den: b}, true
	}
	if len(ts) != 1 {
		return nil, false
	}
	t := ts[0]
	switch def.typ {
	case lengthType:
		switch {
		case t.Type == css.Dimension && css.KindOf(asciiLower(t.Unit)) == css.LengthUnit:
			return &Value{Kind: Dimension, Num: t.Num, Unit: asciiLower(t.Unit)}, true
		case t.Type == css.Number && t.Num == 0:
			return &Value{Kind: Number, Num: 0, Integer: t.Integer}, true
		case css.IsMathFunction(t):
			return mathValue(t, css.LengthUnit)
		}
	case ratioType:
		if a, ok := ratioTerm(t); ok {
			return &Value{Kind: Ratio, Num: a, Den: 1}, true
		}
	case resolutionType:
		switch {
		case t.Type == css.Dimension && css.KindOf(asciiLower(t.Unit)) == css.ResolutionUnit:
			return &Value{Kind: Dimension, Num: t.Num, Unit: asciiLower(t.Unit)}, true
		case isKeyword(t, "infinite"):
			return &Value{Kind: Ident, Ident: "infinite"}, true
		case css.IsMathFunction(t):
			return mathValue(t, css.ResolutionUnit)
		}
	case integerType:
		if t.Type == css.Number && t.Integer {
			return &Value{Kind: Number, Num: t.Num, Integer: true}, true
		}
	case numberType:
		switch {
		case t.Type == css.Number:
			return &Value{Kind: Number, Num: t.Num, Integer: t.Integer}, true
		case css.IsMathFunction(t):
			return mathValue(t, css.NumberUnit)
		}
	case discreteType:
		if def.keywords == nil { // grid: <mq-boolean>
			if t.Type == css.Number && t.Integer && (t.Num == 0 || t.Num == 1) {
				return &Value{Kind: Number, Num: t.Num, Integer: true}, true
			}
			return nil, false
		}
		if t.Type == css.Ident {
			kw := asciiLower(t.Value)
			for _, k := range def.keywords {
				if k == kw {
					return &Value{Kind: Ident, Ident: kw}, true
				}
			}
		}
	}
	return nil, false
}

func ratioTerm(t css.Value) (float64, bool) {
	if t.Type == css.Number && t.Num >= 0 {
		return t.Num, true
	}
	return 0, false
}

func mathValue(t css.Value, kind css.UnitKind) (*Value, bool) {
	m, err := css.ParseMath(t)
	if err != nil {
		return nil, false
	}
	// Check the type with every relative unit counted as 1.
	q, err := m.Eval(&css.MathEnv{Length: func(v float64, _ string) (float64, bool) { return v, true }})
	if err != nil || css.KindOf(q.Unit) != kind {
		return nil, false
	}
	return &Value{Kind: MathValue, Math: m}, true
}

// String serializes the list as CSSOM does (MediaList.mediaText).
func (l List) String() string {
	var b strings.Builder
	for i, q := range l {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(q.String())
	}
	return b.String()
}

// String serializes the query.
func (q *Query) String() string {
	if q.Invalid {
		return "not all"
	}
	var b strings.Builder
	switch {
	case q.Not:
		b.WriteString("not ")
	case q.Only:
		b.WriteString("only ")
	}
	if q.Type != "" && (q.Type != "all" || q.Cond == nil || q.Not || q.Only) {
		b.WriteString(css.EscapeIdent(q.Type))
		if q.Cond != nil {
			b.WriteString(" and ")
		}
	}
	if q.Cond != nil {
		q.Cond.write(&b)
	}
	return b.String()
}

// String serializes the condition.
func (c *Condition) String() string {
	var b strings.Builder
	c.write(&b)
	return b.String()
}

func (c *Condition) write(b *strings.Builder) {
	switch c.Kind {
	case FeatureCond:
		b.WriteByte('(')
		c.Feature.write(b)
		b.WriteByte(')')
	case NotCond:
		b.WriteString("not ")
		c.Children[0].write(b)
	case AndCond, OrCond:
		for i, x := range c.Children {
			if i > 0 {
				if c.Kind == AndCond {
					b.WriteString(" and ")
				} else {
					b.WriteString(" or ")
				}
			}
			x.write(b)
		}
	case ParensCond:
		b.WriteByte('(')
		c.Children[0].write(b)
		b.WriteByte(')')
	case UnknownCond:
		b.WriteString(css.Serialize([]css.Value{c.Raw}))
	}
}

// String serializes the feature, without the parentheses.
func (f *Feature) String() string {
	var b strings.Builder
	f.write(&b)
	return b.String()
}

func (f *Feature) write(b *strings.Builder) {
	switch f.Form {
	case Boolean:
		b.WriteString(f.Name)
	case Plain:
		if f.Prefix != "" {
			if strings.HasPrefix(f.Name, "-webkit-") {
				b.WriteString("-webkit-" + f.Prefix + "-" + f.Name[len("-webkit-"):])
			} else {
				b.WriteString(f.Prefix + "-" + f.Name)
			}
		} else {
			b.WriteString(f.Name)
		}
		b.WriteString(": ")
		b.WriteString(f.Value.String())
	case Range:
		if f.Left != nil {
			b.WriteString(f.Left.String())
			b.WriteString(" " + f.LeftOp.String() + " ")
		}
		b.WriteString(f.Name)
		if f.Right != nil {
			b.WriteString(" " + f.RightOp.String() + " ")
			b.WriteString(f.Right.String())
		}
	}
}

// String serializes the value.
func (v *Value) String() string {
	switch v.Kind {
	case Number:
		return css.FormatNumber(v.Num)
	case Dimension:
		return css.FormatNumber(v.Num) + v.Unit
	case Ratio:
		return css.FormatNumber(v.Num) + " / " + css.FormatNumber(v.Den)
	case Ident:
		return v.Ident
	case MathValue:
		return v.Math.Serialize()
	}
	return ""
}

// asciiEqualFold reports whether a and b are equal under ASCII case
// folding only (strings.EqualFold also folds U+017F to s and U+212A to k).
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// asciiLower lowers ASCII letters only (strings.ToLower also maps U+212A
// to k).
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
