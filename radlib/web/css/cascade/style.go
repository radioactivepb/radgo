package cascade

import (
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/property"
	"git.radon.win/radon/radgo/radlib/web/css/selector"
)

// Options describe the element whose style [Cascade.Style] computes,
// beyond the element itself.
type Options struct {
	// PseudoElement selects a pseudo-element of the element ("before",
	// "::marker", "part(label)"); "" means the element itself.
	PseudoElement string
	// Parent is the style values are inherited from: the parent
	// element's, or the originating element's for a pseudo-element. Nil
	// means the root of the tree, where inherit gives initial values.
	Parent *Style
	// Inline holds the declarations of the element's style attribute.
	Inline []css.Declaration
	// Hints are presentational hints (HTML attributes such as width or
	// bgcolor): author declarations that lose to every style sheet rule.
	Hints []css.Declaration
	// Animations and Transitions hold the current values of running CSS
	// animations and transitions, which take part in the cascade as
	// their own origins: animations above normal declarations,
	// transitions above everything.
	Animations, Transitions []css.Declaration
	// Context, if set, replaces the cascade's selector matching
	// context for this element.
	Context *selector.Context
}

// Source tells where a declaration comes from.
type Source uint8

// The sources of declarations.
const (
	FromRule       Source = iota // a style sheet rule
	FromInline                   // the style attribute
	FromHint                     // a presentational hint
	FromAnimation                // a running animation
	FromTransition               // a running transition
)

// String returns "rule", "inline", "hint", "animation" or "transition".
func (s Source) String() string {
	switch s {
	case FromRule:
		return "rule"
	case FromInline:
		return "inline"
	case FromHint:
		return "hint"
	case FromAnimation:
		return "animation"
	case FromTransition:
		return "transition"
	}
	return "source(" + itoa(int(s)) + ")"
}

// A Declaration is a declaration that applies to an element, with
// where it comes from: what developer tools show in a styles pane.
type Declaration struct {
	// Property is the longhand or custom property it sets. Logical
	// properties are reported under the physical property they map to;
	// Decl.Name has the name as written.
	Property string
	// Value is the declared value for Property: the shorthand's
	// expansion for that longhand, or, when the value holds var(), the
	// whole value as written.
	Value     []css.Value
	Important bool
	Origin    Origin
	Source    Source
	// Layer is the dotted name of the cascade layer, "" when unlayered.
	Layer string
	// Specificity, Selector, Rule and Sheet describe the style rule
	// (hints from a Hints sheet report zero specificity); they are zero
	// for other sources.
	Specificity selector.Specificity
	Selector    *selector.Complex
	Rule        *css.Rule
	Sheet       *Sheet
	// Decl is the declaration as written, which may be a shorthand.
	Decl *css.Declaration
}

// cand is a declaration competing in the cascade.
type cand struct {
	d        *decl
	oi       int8 // origin and importance rank
	attached bool // from the style attribute
	rank     int  // layer rank, negated for important declarations
	layer    *layer
	spec     selector.Specificity
	order    int
	pos      int // position in the declaration list, for ties within a rule
	src      Source
	e        *entry
}

// Ranks of origin and importance, lowest precedence first.
const (
	oiUA int8 = iota
	oiUser
	oiAuthor
	oiAnimation
	oiAuthorImportant
	oiUserImportant
	oiUAImportant
	oiTransition
)

// oiOf ranks an origin and importance.
func oiOf(o Origin, important bool) int8 {
	switch o {
	case UserAgent:
		if important {
			return oiUAImportant
		}
		return oiUA
	case User:
		if important {
			return oiUserImportant
		}
		return oiUser
	}
	if important {
		return oiAuthorImportant
	}
	return oiAuthor
}

// originClass groups ranks by origin, for revert.
func originClass(oi int8) int8 {
	switch oi {
	case oiUA, oiUAImportant:
		return 0
	case oiUser, oiUserImportant:
		return 1
	}
	return 2
}

// beats reports whether a takes precedence over b.
func (a *cand) beats(b *cand) bool {
	if a.oi != b.oi {
		return a.oi > b.oi
	}
	if a.attached != b.attached {
		return a.attached
	}
	if a.rank != b.rank {
		return a.rank > b.rank
	}
	if c := a.spec.Compare(b.spec); c != 0 {
		return c > 0
	}
	if a.order != b.order {
		return a.order > b.order
	}
	return a.pos > b.pos
}

// A Style is the result of the cascade for one element or
// pseudo-element. Values are computed on demand and remembered, so a
// Style is not safe for concurrent use.
type Style struct {
	copied int // component values copied by var() so far, see maxCopied
	c      *Cascade
	idx    *index
	el     selector.Element
	pseudo string
	parent *Style

	cands     map[string][]*cand // by property (physical longhand or custom), best first
	win       map[string]*cand
	custom    map[string][]css.Value // computed custom properties; absent = guaranteed-invalid
	computed  map[string][]css.Value
	resolving *customState // while the custom properties are computed
	busy      map[string]bool
	wm, dir   string
}

// Element returns the element the style is for.
func (s *Style) Element() selector.Element { return s.el }

// PseudoElement returns the pseudo-element the style is for, or "".
func (s *Style) PseudoElement() string { return s.pseudo }

// Parent returns the style values are inherited from, or nil.
func (s *Style) Parent() *Style { return s.parent }

// Cascade returns the cascade that computed the style.
func (s *Style) Cascade() *Cascade { return s.c }

// Style computes the style of an element, or of one of its
// pseudo-elements. The parent's style, which values inherit from, is
// given in o.Parent, so styling a tree goes from the root down.
func (c *Cascade) Style(e selector.Element, o Options) *Style {
	idx := c.index()
	s := &Style{
		c: c, idx: idx, el: e, pseudo: normalizePseudo(o.PseudoElement), parent: o.Parent,
		cands: map[string][]*cand{}, win: map[string]*cand{},
		computed: map[string][]css.Value{},
	}
	ctx := c.Context
	if o.Context != nil {
		ctx = *o.Context
	}
	ctx.Scope = nil
	groups := map[string][]*cand{}
	add := func(cd *cand) { groups[cd.d.name] = append(groups[cd.d.name], cd) }

	if b := idx.buckets[s.pseudo]; b != nil && e != nil {
		b.candidates(e, func(en *entry) {
			if !en.sel.Match(e, &ctx) || !pseudoStateMatches(en.sel, e, &ctx) {
				return
			}
			for i := range en.node.decls {
				d := &en.node.decls[i]
				cd := &cand{d: d, oi: oiOf(en.origin, d.important), layer: en.layer, spec: en.spec, order: en.order, pos: i, src: FromRule, e: en}
				if en.hint {
					cd.oi, cd.layer, cd.spec, cd.rank, cd.src = oiAuthor, nil, selector.Specificity{}, -1, FromHint
				}
				add(cd)
			}
		})
	}
	k := &compiler{c: c, reg: c.reg}
	extra := func(ds []css.Declaration, src Source) {
		for i, d := range k.decls(ds) {
			cd := &cand{d: &d, pos: i, src: src}
			switch src {
			case FromInline:
				cd.oi, cd.attached = oiOf(Author, d.important), true
			case FromHint:
				if d.important {
					continue
				}
				cd.oi, cd.rank = oiAuthor, -1
			case FromAnimation:
				cd.oi = oiAnimation
			case FromTransition:
				cd.oi = oiTransition
			}
			add(cd)
		}
	}
	extra(o.Hints, FromHint)
	extra(o.Inline, FromInline)
	extra(o.Animations, FromAnimation)
	extra(o.Transitions, FromTransition)

	// Layer ranks are final now; important declarations reverse them.
	for _, list := range groups {
		for _, cd := range list {
			if cd.layer != nil {
				cd.rank = cd.layer.rank
				if cd.d.important {
					cd.rank = -cd.rank
				}
			}
		}
	}

	// Custom properties and the properties that they and logical properties
	// depend on are settled first.
	for name, list := range groups {
		if strings.HasPrefix(name, "--") || settledFirst[name] {
			s.settle(name, list)
			delete(groups, name)
		}
	}
	s.computeCustom()
	s.wm = identOf(s.Value("writing-mode"), "horizontal-tb")
	s.dir = identOf(s.Value("direction"), "ltr")
	merged := map[string][]*cand{}
	for name, list := range groups {
		phys := physical(name, s.wm, s.dir)
		merged[phys] = append(merged[phys], list...)
	}
	for name, list := range merged {
		s.settle(name, list)
	}
	return s
}

// settledFirst are the properties that logical ones depend on, and those that
// a Compute function needs for the lengths and colors of registered custom
// properties.
var settledFirst = map[string]bool{
	"writing-mode": true, "direction": true, "text-orientation": true,
	"font-family": true, "font-size": true, "font-size-adjust": true, "font-style": true, "font-weight": true, "font-width": true,
	"line-height": true, "zoom": true, "color": true, "color-scheme": true,
}

// settle sorts a property's candidates and picks the winner, rolling
// back for revert and revert-layer.
func (s *Style) settle(name string, list []*cand) {
	sort.SliceStable(list, func(i, j int) bool { return list[i].beats(list[j]) })
	s.cands[name] = list
	type skip struct {
		layer    bool // revert-layer: same origin, importance, attachment and layer
		oi       int8
		attached bool
		l        *layer
	}
	var skips []skip
next:
	for _, cd := range list {
		for _, sk := range skips {
			if sk.layer {
				if cd.oi == sk.oi && cd.attached == sk.attached && cd.layer == sk.l {
					continue next
				}
			} else if originClass(cd.oi) == sk.oi {
				continue next
			}
		}
		if !cd.d.sub {
			if kw, ok := property.IsWideKeyword(cd.d.value); ok {
				switch {
				case kw == "revert" || (kw == "revert-layer" && (cd.oi == oiAnimation || cd.oi == oiTransition)):
					skips = append(skips, skip{oi: originClass(cd.oi)})
					continue
				case kw == "revert-layer":
					skips = append(skips, skip{layer: true, oi: cd.oi, attached: cd.attached, l: cd.layer})
					continue
				}
			}
		}
		s.win[name] = cd
		return
	}
}

// pseudoStateMatches checks user-action pseudo-classes after a
// pseudo-element (::before:hover) through the context's hook.
func pseudoStateMatches(c *selector.Complex, e selector.Element, ctx *selector.Context) bool {
	for i := range c.PseudoState {
		if ctx.PseudoClass == nil {
			return false
		}
		if m, known := ctx.PseudoClass(e, &c.PseudoState[i]); !known || !m {
			return false
		}
	}
	return true
}

// identOf returns the ident of a one-ident value, lowercased, or def.
func identOf(v []css.Value, def string) string {
	v = trim(v)
	if len(v) == 1 && v[0].Type == css.Ident {
		return strings.ToLower(v[0].Value)
	}
	return def
}

// Names returns the properties that have a cascaded value on the
// element (longhands under their physical names, and custom
// properties), sorted.
func (s *Style) Names() []string {
	out := make([]string, 0, len(s.win))
	for n := range s.win {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Declared returns the declaration that won the cascade for a property,
// or nil when none applies (the value is then inherited or initial). A
// logical property name is mapped to its physical property first.
func (s *Style) Declared(name string) *Declaration {
	name = s.canonical(name)
	if cd := s.win[name]; cd != nil {
		return s.info(name, cd)
	}
	return nil
}

// Declarations returns every declaration for a property that applies
// to the element, winner first (when there is one), in cascade order.
func (s *Style) Declarations(name string) []*Declaration {
	name = s.canonical(name)
	list := s.cands[name]
	out := make([]*Declaration, 0, len(list))
	if w := s.win[name]; w != nil {
		out = append(out, s.info(name, w))
	}
	for _, cd := range list {
		if cd != s.win[name] {
			out = append(out, s.info(name, cd))
		}
	}
	return out
}

// info describes a candidate.
func (s *Style) info(name string, cd *cand) *Declaration {
	d := &Declaration{
		Property: name, Value: cd.d.value, Important: cd.d.important,
		Source: cd.src, Decl: cd.d.src,
	}
	switch cd.oi {
	case oiUA, oiUAImportant:
		d.Origin = UserAgent
	case oiUser, oiUserImportant:
		d.Origin = User
	default:
		d.Origin = Author
	}
	if cd.e != nil {
		d.Specificity, d.Selector, d.Rule, d.Sheet = cd.spec, cd.e.sel, cd.e.node.rule, cd.e.node.sheet
		if cd.layer != nil {
			d.Layer = cd.layer.name
		}
	}
	return d
}

// canonical returns the name a property is stored under: custom names
// as they are, others lowercased, de-aliased and mapped from logical to
// physical.
func (s *Style) canonical(name string) string {
	if strings.HasPrefix(name, "--") {
		return name
	}
	name = strings.ToLower(name)
	if p := s.c.reg.Lookup(name); p != nil {
		name = p.Name
	}
	return physical(name, s.wm, s.dir)
}

// Value returns the computed value of a longhand: the cascaded value
// with var() substituted and CSS-wide keywords resolved, inherited from
// the parent or initial when nothing is declared, then passed through
// the cascade's Compute function. Logical properties give the value of
// the physical property they map to. Custom properties give their
// computed value, as [Style.Custom] does. Shorthands and unknown
// properties give nil.
func (s *Style) Value(name string) []css.Value {
	if v, ok := s.computed[name]; ok {
		// Computed values are stored under canonical names, so a hit
		// needs no canonicalization.
		return v
	}
	if strings.HasPrefix(name, "--") {
		v, _ := s.Custom(name)
		return v
	}
	name = s.canonical(name)
	if v, ok := s.computed[name]; ok {
		return v
	}
	p := s.c.reg.Lookup(name)
	if p == nil || p.IsShorthand() {
		return nil
	}
	v, inherited := s.specified(p)
	if !inherited && s.c.Compute != nil && !s.busy[name] {
		if s.busy == nil {
			s.busy = map[string]bool{}
		}
		s.busy[name] = true
		v = s.c.Compute(s, name, v)
		delete(s.busy, name)
	}
	if !s.busy[name] {
		s.computed[name] = v
	}
	return v
}

// Specified returns the specified value of a longhand: like
// [Style.Value] but without the Compute step, and with "inherit" giving
// the parent's computed value.
func (s *Style) Specified(name string) []css.Value {
	if strings.HasPrefix(name, "--") {
		v, _ := s.Custom(name)
		return v
	}
	name = s.canonical(name)
	p := s.c.reg.Lookup(name)
	if p == nil || p.IsShorthand() {
		return nil
	}
	v, _ := s.specified(p)
	return v
}

// specified resolves a longhand's specified value, and reports whether
// it was inherited (and so is already computed).
func (s *Style) specified(p *property.Property) ([]css.Value, bool) {
	cd := s.win[p.Name]
	if cd == nil {
		return s.defaulted(p, "unset")
	}
	v := cd.d.value
	if cd.d.sub {
		var ok bool
		v, ok = s.substitute(v)
		if !ok {
			return s.defaulted(p, "unset")
		}
		if cd.d.shorthand != "" {
			if kw, ok := property.IsWideKeyword(v); ok {
				return s.defaulted(p, kw)
			}
			if cd.d.shorthand == "all" {
				return s.defaulted(p, "unset")
			}
			sh := s.c.reg.Lookup(cd.d.shorthand)
			vals, ok := s.c.reg.Expand(cd.d.shorthand, v)
			if sh == nil || !ok {
				return s.defaulted(p, "unset")
			}
			v = nil
			for i, l := range sh.Longhands {
				if l == cd.d.name {
					v = vals[i]
				}
			}
			if v == nil {
				return s.defaulted(p, "unset")
			}
		} else if _, wide := property.IsWideKeyword(v); !wide && !s.c.reg.Valid(cd.d.name, v) {
			return s.defaulted(p, "unset")
		}
	}
	v = trim(v)
	if kw, ok := property.IsWideKeyword(v); ok {
		return s.defaulted(p, kw)
	}
	return v, false
}

// defaulted applies a CSS-wide keyword. revert and revert-layer reach
// here only after var() substitution, and act as unset.
func (s *Style) defaulted(p *property.Property, kw string) ([]css.Value, bool) {
	switch kw {
	case "initial":
		return s.c.initialValue(p), false
	case "inherit":
		if s.parent == nil {
			return s.c.initialValue(p), false
		}
		return s.parent.Value(p.Name), true
	}
	if p.Inherited && s.parent != nil {
		return s.parent.Value(p.Name), true
	}
	return s.c.initialValue(p), false
}
