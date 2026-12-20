package property

import (
	"math"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/web/css"
)

// DefaultMaxSteps is the step budget of one match by [Registry.Match],
// [Registry.Valid] and [Registry.Captures]: each grammar node tried
// against a position in the value costs one step. A match that needs
// more steps (an ambiguous grammar against a pathological value)
// reports false instead of backtracking for ages. Callers that run
// their own matching work can size their limits relative to it.
const DefaultMaxSteps = 100000

// maxSteps is the budget the matcher applies.
const maxSteps = DefaultMaxSteps

type matcher struct {
	reg   *Registry
	steps int
	depth int
	// capturing records which type and property references matched
	// which tokens (see Registry.Captures).
	capturing bool
	capDepth  int
	caps      []Capture
}

// A Capture records that a type (<length>) or property reference
// (<'margin-top'>) in a grammar matched the tokens [Start, End) of the
// whitespace-free value. Depth counts the references it is nested in.
type Capture struct {
	Name       string // the type or property name, without <> or quotes
	Property   bool   // a property reference (<'name'>), not a type
	Start, End int    // the matched tokens, as indexes into the values
	Depth      int    // the number of references this one is nested in
}

// Captures matches like [Registry.Match] and also reports which type
// and property references matched which tokens, in the order they
// start (outer before inner). Tokens is the value without whitespace,
// which Start and End index. Shorthand expansion is built on it.
func (r *Registry) Captures(s *Syntax, vs []css.Value) (caps []Capture, tokens []css.Value, ok bool) {
	ts := nonWS(vs)
	m := &matcher{reg: r, capturing: true}
	if !m.match(s.root, ts, 0, func(j int) bool { return j == len(ts) }) {
		return nil, ts, false
	}
	caps = m.caps
	sort.SliceStable(caps, func(a, b int) bool {
		if caps[a].Start != caps[b].Start {
			return caps[a].Start < caps[b].Start
		}
		return caps[a].Depth < caps[b].Depth
	})
	return caps, ts, true
}

// record wraps a continuation so that a successful match of the named
// reference from i is recorded.
func (m *matcher) record(name string, prop bool, i int, k func(int) bool) func(int) bool {
	if !m.capturing {
		return k
	}
	depth := m.capDepth
	return func(j int) bool {
		m.caps = append(m.caps, Capture{Name: name, Property: prop, Start: i, End: j, Depth: depth})
		n := len(m.caps)
		if k(j) {
			return true
		}
		m.caps = m.caps[:n-1]
		return false
	}
}

// Match reports whether the component values match the syntax, with
// types and property references resolved in r. Whitespace between
// values is insignificant; CSS-wide keywords and var() are not handled
// here (see [Registry.Valid]). A match that takes more than
// [DefaultMaxSteps] steps (an ambiguous grammar against a pathological
// value) reports false.
func (r *Registry) Match(s *Syntax, vs []css.Value) bool {
	ts := nonWS(vs)
	m := &matcher{reg: r}
	return m.match(s.root, ts, 0, func(j int) bool { return j == len(ts) })
}

func nonWS(vs []css.Value) []css.Value {
	out := make([]css.Value, 0, len(vs))
	for _, v := range vs {
		if v.Type != css.Whitespace {
			out = append(out, v)
		}
	}
	return out
}

func (m *matcher) match(n *node, ts []css.Value, i int, k func(int) bool) bool {
	m.steps++
	if m.steps > maxSteps {
		return false
	}
	if n.required {
		inner := *n
		inner.required = false
		return m.match(&inner, ts, i, func(j int) bool { return j > i && k(j) })
	}
	switch n.kind {
	case kwNode:
		return i < len(ts) && ts[i].Type == css.Ident && strings.EqualFold(ts[i].Value, n.name) && k(i+1)
	case litNode:
		return i < len(ts) && isLiteral(ts[i], n.name) && k(i+1)
	case fnNode:
		if i >= len(ts) || ts[i].Type != css.Function || !strings.EqualFold(ts[i].Value, n.name) {
			return false
		}
		inner := nonWS(ts[i].Children)
		if len(n.kids) == 0 {
			return len(inner) == 0 && k(i+1)
		}
		m.depth++
		ok := m.depth < 64 && m.match(n.kids[0], inner, 0, func(j int) bool { return j == len(inner) })
		m.depth--
		return ok && k(i+1)
	case parenNode, bracketNode:
		want := css.LeftParen
		if n.kind == bracketNode {
			want = css.LeftBracket
		}
		if i >= len(ts) || ts[i].Type != want {
			return false
		}
		inner := nonWS(ts[i].Children)
		if len(n.kids) == 0 {
			return len(inner) == 0 && k(i+1)
		}
		m.depth++
		ok := m.depth < 64 && m.match(n.kids[0], inner, 0, func(j int) bool { return j == len(inner) })
		m.depth--
		return ok && k(i+1)
	case typeNode:
		return m.matchType(n, ts, i, k)
	case propNode:
		p := m.reg.Lookup(n.name)
		if p == nil || p.Syntax() == nil {
			return false
		}
		return m.sub(p.Syntax().root, ts, i, m.record(n.name, true, i, k))
	case seqNode:
		return m.seq(n.kids, ts, i, segState{}, k)
	case oneNode:
		for _, kid := range n.kids {
			if m.match(kid, ts, i, k) {
				return true
			}
		}
		return false
	case allNode:
		return m.all(n.kids, 0, ts, i, k)
	case anyNode:
		return m.any(n.kids, 0, ts, i, k)
	case multNode:
		return m.mult(n, 0, ts, i, k)
	}
	return false
}

// sub matches a referenced definition, guarding against reference
// cycles in the data.
func (m *matcher) sub(n *node, ts []css.Value, i int, k func(int) bool) bool {
	if m.depth >= 64 {
		return false
	}
	// depth and capDepth are dynamic: restore them around the
	// continuation, which runs in the caller's context.
	m.depth++
	m.capDepth++
	ok := m.match(n, ts, i, func(j int) bool {
		m.depth--
		m.capDepth--
		r := k(j)
		m.depth++
		m.capDepth++
		return r
	})
	m.depth--
	m.capDepth--
	return ok
}

// seq matches components in order. A comma in the grammar is omitted
// when everything between it and the previous comma (or the start) was
// omitted, or when everything after it is, and is then not allowed
// (CSS Values 4, 2.6). A comma that starts a sequence is a plain
// literal, as in "<x> [ , <y> ]?".
type segState struct {
	items    int  // grammar items since the last comma
	consumed bool // whether they matched any tokens
	trailing bool // a trailing comma was omitted: nothing more may match
}

func (m *matcher) seq(kids []*node, ts []css.Value, i int, st segState, k func(int) bool) bool {
	if len(kids) == 0 {
		return k(i)
	}
	kid := kids[0]
	if kid.kind == litNode && kid.name == "," && st.items > 0 && !st.trailing {
		if !st.consumed {
			return m.seq(kids[1:], ts, i, segState{}, k)
		}
		if i < len(ts) && ts[i].Type == css.Comma &&
			m.seq(kids[1:], ts, i+1, segState{}, func(j int) bool { return j > i+1 && k(j) }) {
			return true
		}
		return m.seq(kids[1:], ts, i, segState{trailing: true}, k)
	}
	return m.match(kid, ts, i, func(j int) bool {
		if st.trailing && j != i {
			return false
		}
		next := st
		next.items++
		next.consumed = st.consumed || j > i
		return m.seq(kids[1:], ts, j, next, k)
	})
}

// all matches "a && b && c": every component once, in any order.
func (m *matcher) all(kids []*node, used uint64, ts []css.Value, i int, k func(int) bool) bool {
	if used == 1<<len(kids)-1 {
		return k(i)
	}
	for idx, kid := range kids {
		if used&(1<<idx) != 0 {
			continue
		}
		if m.match(kid, ts, i, func(j int) bool { return m.all(kids, used|1<<idx, ts, j, k) }) {
			return true
		}
	}
	return false
}

// any matches "a || b || c": one or more components, in any order,
// trying to take as many as possible first.
func (m *matcher) any(kids []*node, used uint64, ts []css.Value, i int, k func(int) bool) bool {
	for idx, kid := range kids {
		if used&(1<<idx) != 0 {
			continue
		}
		if m.match(kid, ts, i, func(j int) bool { return j > i && m.any(kids, used|1<<idx, ts, j, k) }) {
			return true
		}
	}
	return used != 0 && k(i)
}

func (m *matcher) mult(n *node, count int, ts []css.Value, i int, k func(int) bool) bool {
	if n.hi < 0 || count < n.hi {
		start := i
		if count > 0 && n.hash {
			if start < len(ts) && ts[start].Type == css.Comma {
				start++
			} else {
				start = -1
			}
		}
		if start >= 0 && m.match(n.kids[0], ts, start, func(j int) bool {
			if j == i && count >= n.lo {
				return false // an empty repetition makes no progress
			}
			return m.mult(n, count+1, ts, j, k)
		}) {
			return true
		}
	}
	return count >= n.lo && k(i)
}

func isLiteral(v css.Value, lit string) bool {
	switch lit {
	case ",":
		return v.Type == css.Comma
	case ":":
		return v.Type == css.Colon
	case ";":
		return v.Type == css.Semicolon
	}
	return v.Type == css.Delim && v.Value == lit
}

// matchType matches a <type>: a built-in token type or a definition in
// the registry.
func (m *matcher) matchType(n *node, ts []css.Value, i int, k func(int) bool) bool {
	switch n.name {
	case "declaration-value", "any-value":
		// One or more of anything; try the longest run first.
		for j := len(ts); j > i; j-- {
			if k(j) {
				return true
			}
		}
		return false
	}
	if ok, native := m.native(n, ts, i); native {
		return ok && m.record(n.name, false, i, k)(i+1)
	}
	s := m.reg.Type(n.name)
	if s == nil {
		return false
	}
	return m.sub(s.root, ts, i, m.record(n.name, false, i, k))
}

// numericKinds maps the built-in numeric types to the unit kinds they
// accept.
var numericKinds = map[string][]css.UnitKind{
	"length":               {css.LengthUnit},
	"percentage":           {css.PercentUnit},
	"length-percentage":    {css.LengthUnit, css.PercentUnit},
	"number":               {css.NumberUnit},
	"integer":              {css.NumberUnit},
	"angle":                {css.AngleUnit},
	"angle-percentage":     {css.AngleUnit, css.PercentUnit},
	"time":                 {css.TimeUnit},
	"time-percentage":      {css.TimeUnit, css.PercentUnit},
	"frequency":            {css.FrequencyUnit},
	"frequency-percentage": {css.FrequencyUnit, css.PercentUnit},
	"resolution":           {css.ResolutionUnit},
	"flex":                 {css.FlexUnit},
	"number-percentage":    {css.NumberUnit, css.PercentUnit},
}

// native checks the built-in single-token types. It reports native
// false for types it does not implement.
func (m *matcher) native(n *node, ts []css.Value, i int) (ok, native bool) {
	kinds, numeric := numericKinds[n.name]
	if numeric {
		return i < len(ts) && numericOK(n, kinds, ts[i]), true
	}
	switch n.name {
	case "zero":
		return i < len(ts) && ts[i].Type == css.Number && ts[i].Num == 0, true
	case "dimension":
		return i < len(ts) && ts[i].Type == css.Dimension, true
	case "ident":
		return i < len(ts) && ts[i].Type == css.Ident, true
	case "custom-ident":
		return i < len(ts) && ts[i].Type == css.Ident && !reservedIdent(ts[i].Value), true
	case "dashed-ident", "custom-property-name":
		return i < len(ts) && ts[i].Type == css.Ident && strings.HasPrefix(ts[i].Value, "--") && len(ts[i].Value) > 2, true
	case "string":
		return i < len(ts) && ts[i].Type == css.String, true
	case "url":
		return i < len(ts) && isURL(ts[i]), true
	case "hex-color", "hash-token":
		return i < len(ts) && ts[i].Type == css.Hash, true
	case "ident-token":
		return i < len(ts) && ts[i].Type == css.Ident, true
	case "function-token":
		return i < len(ts) && ts[i].Type == css.Function, true
	case "color":
		if i >= len(ts) {
			return false, true
		}
		_, err := css.ParseColor(ts[i])
		return err == nil, true
	case "urange":
		return i < len(ts) && ts[i].Type == css.UnicodeRange, true
	}
	return false, false
}

// reservedIdent reports the keywords <custom-ident> excludes everywhere.
func reservedIdent(s string) bool {
	switch strings.ToLower(s) {
	case "initial", "inherit", "unset", "revert", "revert-layer", "default":
		return true
	}
	return false
}

func isURL(v css.Value) bool {
	switch v.Type {
	case css.URL:
		return true
	case css.Function:
		if !strings.EqualFold(v.Value, "url") && !strings.EqualFold(v.Value, "src") {
			return false
		}
		args := nonWS(v.Children)
		return len(args) >= 1 && args[0].Type == css.String
	}
	return false
}

func numericOK(n *node, kinds []css.UnitKind, v css.Value) bool {
	accept := func(k css.UnitKind) bool {
		for _, x := range kinds {
			if x == k {
				return true
			}
		}
		return false
	}
	var val float64
	switch v.Type {
	case css.Number:
		if n.name == "integer" && !v.Integer {
			return false
		}
		// Unitless zero is a valid <length>.
		if !accept(css.NumberUnit) && !(v.Num == 0 && accept(css.LengthUnit)) {
			return false
		}
		val = v.Num
	case css.Percentage:
		if !accept(css.PercentUnit) {
			return false
		}
		val = v.Num
	case css.Dimension:
		if !accept(css.KindOf(strings.ToLower(v.Unit))) {
			return false
		}
		val = v.Num
	case css.Function:
		if !css.IsMathFunction(v) {
			return false
		}
		mth, err := css.ParseMath(v)
		if err != nil {
			return false
		}
		// Resolve relative lengths as 1 px to learn the type; ranges are
		// clamped at computed-value time, not checked here.
		rel := func(v float64, _ string) (float64, bool) { return v, true }
		q, err := mth.Eval(&css.MathEnv{Length: rel})
		if err != nil && accept(css.PercentUnit) && len(kinds) == 2 {
			// A mix such as calc(10px + 5%): let % stand for the other kind.
			unit := map[css.UnitKind]string{css.LengthUnit: "px", css.AngleUnit: "deg",
				css.TimeUnit: "s", css.FrequencyUnit: "hz", css.NumberUnit: ""}[kinds[0]]
			q, err = mth.Eval(&css.MathEnv{Length: rel, Percent: &css.Quantity{Value: 1, Unit: unit}})
		}
		if err != nil {
			return false
		}
		k := css.KindOf(q.Unit)
		if n.name == "integer" {
			return k == css.NumberUnit
		}
		return accept(k)
	default:
		return false
	}
	if n.hasRange && (val < n.min || val > n.max || math.IsNaN(val)) {
		return false
	}
	return true
}
