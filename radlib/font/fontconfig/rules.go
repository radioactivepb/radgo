package fontconfig

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/font/internal/fchook"
)

// kind is the type of a property value.
type kind uint8

const (
	kString kind = iota + 1
	kNumber
	kBool
)

type value struct {
	k kind
	s string
	n float64
	b bool
	// strong is the value's binding. fontconfig's matcher ranks weakly
	// bound families below language support.
	strong bool
}

func (v value) equal(w value) bool { return v.k == w.k && v.s == w.s && v.n == w.n && v.b == w.b }

// objects are the properties this package models, with their types.
// A test of any other property cannot be evaluated (parseMatch and
// parseAlias say what that leaves out); edits of any other property are
// ignored (they change nothing this package reports).
var objects = map[string]kind{
	"family":         kString,
	"lang":           kString,
	"weight":         kNumber,
	"slant":          kNumber,
	"antialias":      kBool,
	"hinting":        kBool,
	"autohint":       kBool,
	"embeddedbitmap": kBool,
	"hintstyle":      kNumber,
	"rgba":           kNumber,
	"lcdfilter":      kNumber,
	"dpi":            kNumber,
}

// constants are fontconfig's named constants (fonts-conf(5), "Constants")
// for the modelled properties. Other constants make the expression
// unsupported.
var constants = map[string]float64{
	"thin": 0, "extralight": 40, "ultralight": 40, "light": 50,
	"demilight": 55, "semilight": 55, "book": 75, "regular": 80,
	"normal": 80, "medium": 100, "demibold": 180, "semibold": 180,
	"bold": 200, "extrabold": 205, "ultrabold": 205, "black": 210,
	"heavy": 210, "extrablack": 215, "ultrablack": 215,
	"roman": 0, "italic": 100, "oblique": 110,
	"hintnone": 0, "hintslight": 1, "hintmedium": 2, "hintfull": 3,
	"unknown": 0, "rgb": 1, "bgr": 2, "vrgb": 3, "vbgr": 4, "none": 5,
	"lcdnone": 0, "lcddefault": 1, "lcdlight": 2, "lcdlegacy": 3,
}

type qual uint8

const (
	qAny qual = iota
	qAll
	qFirst
	qNotFirst
)

type op uint8

const (
	opEq op = iota
	opNotEq
	opLess
	opLessEq
	opMore
	opMoreEq
	opContains
	opNotContains
)

var ops = map[string]op{
	"eq": opEq, "not_eq": opNotEq, "less": opLess, "less_eq": opLessEq,
	"more": opMore, "more_eq": opMoreEq, "contains": opContains,
	"not_contains": opNotContains,
}

type mode uint8

const (
	mAssign mode = iota
	mAssignReplace
	mPrepend
	mPrependFirst
	mAppend
	mAppendLast
	mDelete
	mDeleteAll
)

var modes = map[string]mode{
	"assign": mAssign, "assign_replace": mAssignReplace, "prepend": mPrepend,
	"prepend_first": mPrependFirst, "append": mAppend,
	"append_last": mAppendLast, "delete": mDelete, "delete_all": mDeleteAll,
}

type test struct {
	obj    string
	qual   qual
	op     op
	blanks bool // ignore-blanks="true"
	// noMark is set for a test of another target than its rule's, such
	// as target="pattern" in a font rule: it places no edit.
	noMark bool
	// orig is set for target="pattern" in a font rule: the test reads
	// the pattern as the pattern rules left it, not the face.
	orig bool
	v    value
}

type edit struct {
	obj  string
	mode mode
	vals []value
	// same is set for binding="same": the values take the binding of the
	// value the rule's test matched. strong are then the strongly bound
	// copies of vals.
	same   bool
	strong []value
	// tests run just before this edit: the <test>s between it and the
	// edit before it.
	tests []test
}

// values returns the values to put in for an edit at value idx of vals
// (-1 for an edit at an end of the list, which "same" binds weakly).
func (e *edit) values(vals []value, idx int) []value {
	if e.same && idx >= 0 && vals[idx].strong {
		return e.strong
	}
	return e.vals
}

// rule is an <alias> or a <match>. A <match> runs its tests and edits in
// document order: tests, then each edit after its own tests. The first
// test that fails ends the rule, and the edits before it stay.
type rule struct {
	font bool // target="font"; else pattern
	// shared are an <alias>'s <test> elements, which the rules for its
	// families share. They run first.
	shared []test
	tests  []test // before the first edit
	edits  []edit
}

// parseValue reads one expression element. ok is false for expressions
// this package does not evaluate (<name>, <plus>, <matrix>, ...).
func parseValue(n *node) (value, bool) {
	t := n.value()
	switch n.name {
	case "string":
		if len(t) > maxString {
			return value{}, false
		}
		return value{k: kString, s: t}, true
	case "int", "double":
		f, err := strconv.ParseFloat(t, 64)
		if err != nil {
			return value{}, false
		}
		return value{k: kNumber, n: f}, true
	case "bool":
		switch lowerASCII(t) {
		case "true", "t", "yes", "y", "on", "1":
			return value{k: kBool, b: true}, true
		case "false", "f", "no", "n", "off", "0":
			return value{k: kBool}, true
		}
	case "const":
		if c, ok := constants[lowerASCII(t)]; ok {
			return value{k: kNumber, n: c}, true
		}
	}
	return value{}, false
}

// parseMatch turns a <match> into a rule, which ok says to keep. why is
// non-empty when edits that change something modelled are left out,
// because a test before them cannot be evaluated; the edits before that
// test stay.
func parseMatch(n *node) (r rule, ok bool, why string) {
	switch n.get("target") {
	case "", "pattern":
	case "font":
		r.font = true
	default: // "scan": applies while fontconfig builds its cache
		return r, false, ""
	}
	var bad string
	var tests []test // since the last edit
	for _, k := range n.kids {
		switch k.name {
		case "test":
			if bad != "" {
				continue
			}
			t, reason := parseTest(k, r.font)
			if reason != "" {
				bad = reason
				continue
			}
			tests = append(tests, t)
		case "edit":
			e, ok := parseEdit(k, k.get("name"), k.get("mode"), k.get("binding"))
			switch {
			case !ok:
				continue
			case bad != "":
				why = bad
				continue
			case len(r.edits) == 0:
				r.tests = tests
			default:
				e.tests = tests
			}
			tests = nil
			r.edits = append(r.edits, e)
		}
	}
	return r, len(r.edits) > 0, why
}

func parseTest(n *node, fontRule bool) (test, string) {
	t := test{obj: n.get("name")}
	k, known := objects[t.obj]
	if !known {
		return t, "test on " + t.obj
	}
	tt := n.get("target")
	if tt == "font" && !fontRule {
		return t, "test with target=\"font\" in a pattern rule"
	}
	t.orig = tt == "pattern" && fontRule
	t.noMark = tt == "scan" || t.orig
	switch n.get("qual") {
	case "", "any":
	case "all":
		t.qual = qAll
	case "first":
		t.qual = qFirst
	case "not_first":
		t.qual = qNotFirst
	default:
		return t, "test qual " + n.get("qual")
	}
	c := n.get("compare")
	if c == "" {
		c = "eq"
	}
	o, ok := ops[c]
	if !ok {
		return t, "test compare " + c
	}
	t.op = o
	t.blanks = n.get("ignore-blanks") == "true"
	if len(n.kids) != 1 {
		return t, "test on " + t.obj + " without one value"
	}
	v, ok := parseValue(n.kids[0])
	if !ok || v.k != k {
		return t, "test on " + t.obj + " with <" + n.kids[0].name + ">"
	}
	t.v = v
	return t, ""
}

// parseEdit reads an edit (or an alias list, given its object, mode and
// binding, which is weak unless given).
// Edits of properties this package does not model, or with expressions
// it does not evaluate, are dropped.
func parseEdit(n *node, obj, modeName, binding string) (edit, bool) {
	k, known := objects[obj]
	if !known {
		return edit{}, false
	}
	if modeName == "" {
		modeName = "assign"
	}
	m, ok := modes[modeName]
	if !ok {
		return edit{}, false
	}
	e := edit{obj: obj, mode: m, same: binding == "same"}
	for _, v := range n.kids {
		if obj == "family" && v.name == "family" { // alias lists
			v = &node{name: "string", text: v.text}
		}
		val, ok := parseValue(v)
		if !ok || val.k != k {
			return edit{}, false
		}
		// A property holds no more, so the rest could only cost time: every
		// run of the edit copies them.
		if len(e.vals) < maxValues {
			val.strong = binding == "strong"
			e.vals = append(e.vals, val)
		}
	}
	if e.same {
		e.strong = slices.Clone(e.vals)
		for i := range e.strong {
			e.strong[i].strong = true
		}
	}
	return e, true
}

// parseAlias turns an <alias> into a rule: the alias's <test> elements,
// then a test that any family equals one of the alias's <family> names,
// ignoring blanks, then prefer (prepend), accept (append) and default
// (append_last) edits, as fontconfig does. An alias naming several
// families becomes one rule per family. why is non-empty when one of the
// <test>s cannot be evaluated, which leaves the alias out.
func parseAlias(n *node) (out []rule, why string) {
	var fams []string
	var tests []test
	var edits []edit
	for _, k := range n.kids {
		switch k.name {
		case "family":
			if v := k.value(); len(v) <= maxString {
				fams = append(fams, v)
			}
		case "test":
			t, reason := parseTest(k, false)
			if reason != "" && why == "" {
				why = reason
			}
			tests = append(tests, t)
		case "prefer", "accept", "default":
			m := map[string]string{"prefer": "prepend", "accept": "append", "default": "append_last"}[k.name]
			if e, ok := parseEdit(k, "family", m, n.get("binding")); ok && len(e.vals) > 0 {
				edits = append(edits, e)
			}
		}
	}
	if len(edits) == 0 || len(fams) == 0 {
		return nil, ""
	}
	if why != "" {
		return nil, why
	}
	for _, f := range fams {
		out = append(out, rule{
			shared: tests,
			tests:  []test{{obj: "family", blanks: true, v: value{k: kString, s: f}}},
			edits:  edits,
		})
	}
	return out, ""
}

// pattern is a set of properties, each a list of values.
type pattern map[string][]value

func (p pattern) clone() pattern {
	q := make(pattern, len(p))
	for k, v := range p {
		q[k] = slices.Clone(v)
	}
	return q
}

// compare evaluates "a op b" as FcConfigCompareValue does for the value
// types modelled: strings ignoring case (and blanks if asked, but only for
// eq and not_eq), contains as a substring for strings and as eq for
// numbers and booleans.
func compare(a value, o op, b value, blanks bool) bool {
	if a.k != b.k {
		return o == opNotEq || o == opNotContains
	}
	switch a.k {
	case kString:
		x, y := a.s, b.s
		equal := strings.EqualFold
		if blanks {
			// Only equality ignores them: fontconfig 2.15's contains does
			// not. Every alias compares so, so it must not allocate.
			equal = equalNoBlanks
		}
		switch o {
		case opEq:
			return equal(x, y)
		case opNotEq:
			return !equal(x, y)
		case opContains:
			return strings.Contains(strings.ToLower(x), strings.ToLower(y))
		case opNotContains:
			return !strings.Contains(strings.ToLower(x), strings.ToLower(y))
		}
		return false
	case kBool:
		switch o {
		case opEq, opContains:
			return a.b == b.b
		case opNotEq, opNotContains:
			return a.b != b.b
		}
		return false
	}
	switch o {
	case opEq, opContains:
		return a.n == b.n
	case opNotEq, opNotContains:
		return a.n != b.n
	case opLess:
		return a.n < b.n
	case opLessEq:
		return a.n <= b.n
	case opMore:
		return a.n > b.n
	case opMoreEq:
		return a.n >= b.n
	}
	return false
}

// equalNoBlanks is strings.EqualFold of x and y without their spaces.
func equalNoBlanks(x, y string) bool {
	for {
		x, y = strings.TrimLeft(x, " "), strings.TrimLeft(y, " ")
		if x == "" || y == "" {
			return x == y
		}
		_, n := utf8.DecodeRuneInString(x)
		_, m := utf8.DecodeRuneInString(y)
		if !strings.EqualFold(x[:n], y[:m]) {
			return false
		}
		x, y = x[n:], y[m:]
	}
}

// match evaluates a test against p. It returns whether the test passed
// and the index of the value it matched (-1 for none).
func (t *test) match(p pattern) (bool, int) {
	vals, ok := p[t.obj]
	if !ok || len(vals) == 0 {
		// fontconfig: a missing property passes qual="all", fails the rest.
		return t.qual == qAll, -1
	}
	switch t.qual {
	case qAll:
		for _, v := range vals {
			if !compare(v, t.op, t.v, t.blanks) {
				return false, -1
			}
		}
		return true, 0
	case qFirst:
		if compare(vals[0], t.op, t.v, t.blanks) {
			return true, 0
		}
		return false, -1
	}
	for i := range vals {
		if compare(vals[i], t.op, t.v, t.blanks) {
			// As in fontconfig, qual="not_first" is judged by the first
			// matching value: it fails if that is the first of all, even
			// when a later one matches too.
			if t.qual == qNotFirst && i == 0 {
				return false, -1
			}
			return true, i
		}
	}
	return false, -1
}

// strCost is the work charged for reading a string of n bytes: one unit
// per value plus one per 8 bytes, so that long strings cost what
// comparing them costs. Names in real configurations are short and cost
// one to three units.
func strCost(n int) int { return n >> 3 }

// testCost is the work charged for running t over vals: each value is
// read once and compared with t's value.
func (t *test) cost(vals []value) int {
	c := 1 + len(vals)*(1+strCost(len(t.v.s)))
	for _, v := range vals {
		c += strCost(len(v.s))
	}
	return c
}

// apply runs r over p, as FcConfigSubstituteWithPat does for one rule,
// and returns its cost in work units (see strCost): the values it looked
// at or wrote, and the string bytes it compared. orig is the pattern a
// font rule's target="pattern" tests read. apply stops once the cost is
// over budget.
func (r *rule) apply(p, orig pattern, budget int) (cost int) {
	// at maps a property to the value its edits are placed at, its mark:
	// the first value matched by the first test on it that matched one (a
	// later test on the same property only has to pass, until an edit
	// drops the mark). A property without a mark has its edits at the
	// ends of its list.
	var at map[string]int
	// pass runs tests in order and reports whether all of them passed.
	pass := func(tests []test) bool {
		for i := range tests {
			if cost > budget {
				return false
			}
			t := &tests[i]
			from := p
			if t.orig {
				from = orig
			}
			cost += t.cost(from[t.obj])
			ok, idx := t.match(from)
			if !ok {
				return false
			}
			if _, marked := at[t.obj]; !marked && idx >= 0 && !t.noMark {
				if at == nil {
					at = map[string]int{}
				}
				at[t.obj] = idx
			}
		}
		return true
	}
	if !pass(r.shared) || !pass(r.tests) {
		return cost
	}
	for i := range r.edits {
		e := &r.edits[i]
		if !pass(e.tests) || cost > budget {
			return cost
		}
		idx, matched := at[e.obj]
		vals := p[e.obj]
		if matched && idx >= len(vals) { // cut off at maxValues
			matched = false
		}
		var out []value
		switch {
		case e.mode == mAssign && matched:
			out = slices.Concat(vals[:idx], e.values(vals, idx), vals[idx+1:])
			// The mark moves to the first of the new values.
			if len(e.vals) == 0 {
				delete(at, e.obj)
			}
		case e.mode == mAssign || e.mode == mAssignReplace:
			out = slices.Clone(e.vals)
			delete(at, e.obj)
		case e.mode == mPrepend && matched:
			out = slices.Concat(vals[:idx], e.values(vals, idx), vals[idx:])
			at[e.obj] = idx + len(e.vals)
		case e.mode == mPrepend || e.mode == mPrependFirst:
			out = slices.Concat(e.vals, vals)
			if matched {
				at[e.obj] = idx + len(e.vals)
			}
		case e.mode == mAppend && matched:
			out = slices.Concat(vals[:idx+1], e.values(vals, idx), vals[idx+1:])
		case e.mode == mAppend || e.mode == mAppendLast:
			out = slices.Concat(vals, e.vals)
		case e.mode == mDelete && matched:
			out = slices.Concat(vals[:idx], vals[idx+1:])
			// Here and for delete_all fontconfig 2.15 keeps a pointer to
			// the freed value, and a later edit of the property is
			// undefined (it can crash); the mark is dropped instead, and
			// a later test may set a new one.
			delete(at, e.obj)
		default: // delete without a match, delete_all
			out = nil
			delete(at, e.obj)
		}
		if len(out) > maxValues {
			out = out[:maxValues]
		}
		cost += 1 + len(out)
		if len(out) == 0 {
			delete(p, e.obj)
		} else {
			p[e.obj] = out
		}
	}
	return cost
}

// Slant is a pattern's slant.
type Slant uint8

// Slants. SlantUnset leaves slant out of the pattern.
const (
	SlantUnset Slant = iota
	SlantRoman
	SlantItalic
	SlantOblique
)

// Pattern is the part of a fontconfig query this package evaluates.
type Pattern struct {
	// Families are the requested family names in order, such as
	// ["Helvetica", "sans-serif"]. Rules compare them ignoring case.
	Families []string
	// Lang is a BCP 47 or fontconfig language tag ("ja", "zh-TW",
	// "pt_BR"); it is normalized as fontconfig does (lower case, "-"
	// for "_"). Empty leaves lang out of the pattern, which makes every
	// lang test with qual="any" false. fontconfig itself fills in the
	// locale's language; font/sysfont does the same.
	Lang string
	// Weight is an OpenType weight (400 regular, 700 bold), converted to
	// fontconfig's scale for rules that test it. 0 leaves it out.
	Weight int
	// Slant is the requested slant; SlantUnset leaves it out.
	Slant Slant
}

// NormalizeLang returns tag in fontconfig's form: lower case, "-" for
// "_", without a POSIX locale's ".codeset" and "@modifier" ("ja_JP.UTF-8"
// is "ja-jp"). "C" and "POSIX" give "".
func NormalizeLang(tag string) string {
	if i := strings.IndexAny(tag, ".@"); i >= 0 {
		tag = tag[:i]
	}
	if tag == "C" || tag == "POSIX" {
		return ""
	}
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(tag)), "_", "-")
}

// fcWeight converts an OpenType weight to fontconfig's scale by linear
// interpolation between the points of the two scales' named weights
// (thin 100/0, extralight 200/40, light 300/50, demilight 350/55,
// book 380/75, regular 400/80, medium 500/100, semibold 600/180,
// bold 700/200, extrabold 800/205, black 900/210, extrablack 1000/215).
func fcWeight(w int) float64 {
	pts := [...][2]float64{{100, 0}, {200, 40}, {300, 50}, {350, 55}, {380, 75}, {400, 80},
		{500, 100}, {600, 180}, {700, 200}, {800, 205}, {900, 210}, {1000, 215}}
	x := float64(w)
	if x <= pts[0][0] {
		return 0
	}
	for i := 1; i < len(pts); i++ {
		if x <= pts[i][0] {
			a, b := pts[i-1], pts[i]
			return a[1] + (x-a[0])*(b[1]-a[1])/(b[0]-a[0])
		}
	}
	return 215
}

func (p Pattern) pattern() pattern {
	q := pattern{}
	for _, f := range p.Families {
		if len(q["family"]) < maxValues {
			q["family"] = append(q["family"], value{k: kString, s: f, strong: true})
		}
	}
	if l := NormalizeLang(p.Lang); l != "" {
		q["lang"] = []value{{k: kString, s: l}}
	}
	if p.Weight > 0 {
		q["weight"] = []value{{k: kNumber, n: fcWeight(p.Weight)}}
	}
	if s, ok := map[Slant]float64{SlantRoman: 0, SlantItalic: 100, SlantOblique: 110}[p.Slant]; ok {
		q["slant"] = []value{{k: kNumber, n: s}}
	}
	return q
}

// run applies the rules for one target in order, until maxWork units of
// work (see strCost) have been spent. orig is as for rule.apply: nil for
// the pattern rules.
func (c *Config) run(p, orig pattern, font bool) {
	work := 0
	for i := range c.rules {
		if work > maxWork {
			return
		}
		if c.rules[i].font == font {
			work += c.rules[i].apply(p, orig, maxWork-work)
		}
	}
}

// Substitute runs the configuration's pattern rules (<alias> and
// <match target="pattern">) over p in document order, as
// FcConfigSubstitute does, and returns the resulting family list without
// duplicates (first occurrence kept; names compared ignoring case).
// Generic names such as "sans-serif" stay in the list where fontconfig
// keeps them; callers use the first installed family, or skip names that
// are not installed. The result is a fresh slice.
//
// Edits supported: every mode (assign, assign_replace, prepend,
// prepend_first, append, append_last, delete, delete_all) with
// <string>, <int>, <double>, <bool> and <const> values. Tests supported:
// family, lang, weight, slant and the rendering properties, with every
// compare and qual. A <match>'s tests and edits run in document order,
// and a failing test ends the rule there. Any other test (size,
// pixelsize, prgname, spacing, ...) leaves out the edits after it, or the
// whole <alias>, and is listed in Skipped.
//
// fontconfig's matcher also ranks weakly bound families (most alias
// targets) below language support, so `fc-match sans-serif:lang=ja` can
// pick a font that comes later in this list because it covers Japanese.
// Substitute returns the configuration's order; font/sysfont.Preferred
// returns the matcher's.
func (c *Config) Substitute(p Pattern) []string {
	q := p.pattern()
	c.run(q, nil, false)
	var out []string
	seen := map[string]bool{}
	for _, v := range q["family"] {
		if k := foldKey(v.s); !seen[k] {
			seen[k] = true
			out = append(out, v.s)
		}
	}
	return out
}

func init() {
	fchook.Substitute = func(config any, families []string, lang string) (strong, weak []string) {
		return config.(*Config).substituteBound(Pattern{Families: families, Lang: lang})
	}
}

// substituteBound is Substitute with the families split by binding, as
// fchook.Substitute says.
func (c *Config) substituteBound(p Pattern) (strong, weak []string) {
	q := p.pattern()
	c.run(q, nil, false)
	seen := map[string]bool{}
	for _, v := range q["family"] {
		if k := foldKey(v.s); v.strong && !seen[k] {
			seen[k] = true
			strong = append(strong, v.s)
		}
	}
	for _, v := range q["family"] {
		if k := foldKey(v.s); !seen[k] { // strong ones are all seen
			seen[k] = true
			weak = append(weak, v.s)
		}
	}
	return strong, weak
}

// foldKey maps s to a key that is equal for two strings exactly when
// strings.EqualFold says they are: each rune is replaced by the smallest
// rune of its simple case-folding orbit (invalid bytes by U+FFFD, as
// EqualFold decodes them). It lets a map stand in for pairwise
// EqualFold, which is quadratic in the number of names.
func foldKey(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		// Each ASCII letter's orbit ({k, K, U+212A}, {s, S, U+017F}, ...)
		// has its upper case form as the smallest rune.
		return strings.ToUpper(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		m := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			m = min(m, f)
		}
		b.WriteRune(m)
	}
	return b.String()
}

// Switch is a setting that is on, off, or not set by the configuration.
type Switch uint8

// Switch values.
const (
	Unset Switch = iota
	On
	Off
)

func (s Switch) String() string { return [...]string{"unset", "on", "off"}[s%3] }

// HintStyle is how strongly outlines are fitted to the pixel grid.
type HintStyle uint8

// Hint styles.
const (
	HintUnset HintStyle = iota
	HintNone
	HintSlight
	HintMedium
	HintFull
)

func (h HintStyle) String() string {
	return [...]string{"unset", "none", "slight", "medium", "full"}[h%5]
}

// Subpixel is the order of a screen's subpixels, for subpixel
// antialiasing.
type Subpixel uint8

// Subpixel orders. SubpixelNone means grayscale antialiasing;
// SubpixelUnknown is fontconfig's "unknown" (the renderer decides).
const (
	SubpixelUnset Subpixel = iota
	SubpixelUnknown
	SubpixelRGB
	SubpixelBGR
	SubpixelVRGB
	SubpixelVBGR
	SubpixelNone
)

func (s Subpixel) String() string {
	return [...]string{"unset", "unknown", "rgb", "bgr", "vrgb", "vbgr", "none"}[s%7]
}

// LCDFilter is the filter used with subpixel antialiasing.
type LCDFilter uint8

// LCD filters.
const (
	LCDUnset LCDFilter = iota
	LCDNone
	LCDDefault
	LCDLight
	LCDLegacy
)

func (f LCDFilter) String() string {
	return [...]string{"unset", "none", "default", "light", "legacy"}[f%5]
}

// Rendering holds the rendering settings a configuration (or a desktop)
// chose. A zero field was not set; fontconfig's own defaults for those
// are antialiasing on, hinting on with style full, autohint off,
// embedded bitmaps on, subpixel order unknown, filter none and 75 dpi.
type Rendering struct {
	Antialias      Switch
	Hinting        Switch
	Autohint       Switch
	EmbeddedBitmap Switch
	HintStyle      HintStyle
	Subpixel       Subpixel
	LCDFilter      LCDFilter
	DPI            float64 // 0 when not set
}

// String returns the settings that are set, for logs and tests, such as
// "antialias=on hintstyle=slight rgba=rgb".
func (r Rendering) String() string {
	var b []string
	add := func(name string, s fmt.Stringer, set bool) {
		if set {
			b = append(b, name+"="+s.String())
		}
	}
	add("antialias", r.Antialias, r.Antialias != Unset)
	add("hinting", r.Hinting, r.Hinting != Unset)
	add("autohint", r.Autohint, r.Autohint != Unset)
	add("embeddedbitmap", r.EmbeddedBitmap, r.EmbeddedBitmap != Unset)
	add("hintstyle", r.HintStyle, r.HintStyle != HintUnset)
	add("rgba", r.Subpixel, r.Subpixel != SubpixelUnset)
	add("lcdfilter", r.LCDFilter, r.LCDFilter != LCDUnset)
	if r.DPI != 0 {
		b = append(b, "dpi="+strconv.FormatFloat(r.DPI, 'g', -1, 64))
	}
	return strings.Join(b, " ")
}

// Or returns r with each unset field taken from d. Use it to fill a
// desktop's settings from fontconfig's, or the reverse, by the
// precedence the program wants.
func (r Rendering) Or(d Rendering) Rendering {
	if r.Antialias == Unset {
		r.Antialias = d.Antialias
	}
	if r.Hinting == Unset {
		r.Hinting = d.Hinting
	}
	if r.Autohint == Unset {
		r.Autohint = d.Autohint
	}
	if r.EmbeddedBitmap == Unset {
		r.EmbeddedBitmap = d.EmbeddedBitmap
	}
	if r.HintStyle == HintUnset {
		r.HintStyle = d.HintStyle
	}
	if r.Subpixel == SubpixelUnset {
		r.Subpixel = d.Subpixel
	}
	if r.LCDFilter == LCDUnset {
		r.LCDFilter = d.LCDFilter
	}
	if r.DPI == 0 {
		r.DPI = d.DPI
	}
	return r
}

// Rendering returns the rendering settings for text requested as p and
// drawn with a face of family font (the family the program matched; empty
// means p.Families[0]). It runs the pattern rules over p, then the
// <match target="font"> rules over the chosen face with the pattern's
// rendering settings, as FcFontRenderPrepare and FcConfigSubstitute
// with FcMatchFont do. A font rule's target="pattern" tests see the
// pattern as the pattern rules left it. Its other tests see the face:
// its family, and p's weight and slant as the face's. The face's lang is
// not known, so a test of it sees no value. A test of size or any other
// property not modelled leaves out the edits after it (Skipped lists
// it), as in the per-size unhinting rules many distributions ship.
func (c *Config) Rendering(p Pattern, font string) Rendering {
	q := p.pattern()
	c.run(q, nil, false)
	orig := q.clone() // what target="pattern" tests read
	if font == "" && len(p.Families) > 0 {
		font = p.Families[0]
	}
	delete(q, "family")
	delete(q, "lang") // a face's languages are a coverage set; not modelled
	if font != "" {
		q["family"] = []value{{k: kString, s: font}}
	}
	c.run(q, orig, true)
	return renderingOf(q)
}

// renderingOf reads the rendering properties of q: the first value of
// each.
func renderingOf(q pattern) Rendering {
	var r Rendering
	first := func(obj string) (value, bool) {
		vs := q[obj]
		if len(vs) == 0 {
			return value{}, false
		}
		return vs[0], true
	}
	sw := func(obj string) Switch {
		if v, ok := first(obj); ok {
			if v.b {
				return On
			}
			return Off
		}
		return Unset
	}
	r.Antialias = sw("antialias")
	r.Hinting = sw("hinting")
	r.Autohint = sw("autohint")
	r.EmbeddedBitmap = sw("embeddedbitmap")
	if v, ok := first("hintstyle"); ok && v.n >= 0 && v.n <= 3 && v.n == float64(int(v.n)) {
		r.HintStyle = HintStyle(int(v.n) + 1)
	}
	if v, ok := first("rgba"); ok && v.n >= 0 && v.n <= 5 && v.n == float64(int(v.n)) {
		r.Subpixel = Subpixel(int(v.n) + 1)
	}
	if v, ok := first("lcdfilter"); ok && v.n >= 0 && v.n <= 3 && v.n == float64(int(v.n)) {
		r.LCDFilter = LCDFilter(int(v.n) + 1)
	}
	if v, ok := first("dpi"); ok && v.n > 0 && v.n < 1e6 {
		r.DPI = v.n
	}
	return r
}
