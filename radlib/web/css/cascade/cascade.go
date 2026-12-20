package cascade

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/media"
	"git.radon.win/radon/radgo/radlib/web/css/property"
	"git.radon.win/radon/radgo/radlib/web/css/selector"
)

// A ComputeFunc turns a property's specified value into its computed
// value: resolving em and percentages against the parent's font size,
// colors to absolute colors, and so on. s is the element's style (use
// s.Parent() for the inherited values it depends on, or s.Value for
// the element's own), name the longhand or registered custom property,
// and v the specified value after var() substitution and defaulting.
//
// It is not called for values inherited from the parent, which are
// already computed. Returning v unchanged is always correct for the
// cascade itself.
type ComputeFunc func(s *Style, name string, v []css.Value) []css.Value

// A Cascade holds the style sheets of a document and computes the
// style of its elements: which declarations apply, which one wins for
// each property (by origin, importance, layer, specificity and order of
// appearance), var() substitution, CSS-wide keywords and inheritance.
//
// Configure the exported fields before the first call to Style. A
// Cascade may then be used from several goroutines.
type Cascade struct {
	// Context is the selector matching context: HTML matching rules,
	// quirks mode and the hook for dynamic pseudo-classes (:hover,
	// :focus). Its Scope is ignored.
	Context selector.Context
	// Loader fetches the sheets that @import rules name. When nil (and
	// ImportLoader is nil), @import rules are ignored. It is called while
	// the Cascade compiles an added sheet: in [Cascade.Load], or else on
	// the first Style (or other query) after Add, with the Cascade's
	// lock held. ImportLoader, which can be cancelled, is preferred for
	// loaders that wait on the network. When Load is used, Loader and
	// ImportLoader may be called from several goroutines at once (several
	// Loads, or a Load alongside a compile started by Style); they must
	// be safe for concurrent use.
	Loader Loader
	// ImportLoader, if set, is used instead of Loader. [Cascade.Load]
	// passes it its context; compiles started by Style or another query
	// pass context.Background(). It must be safe for concurrent use, as
	// described for Loader.
	ImportLoader LoaderContext
	// MaxImports bounds the @import rules loaded for one added sheet,
	// counting nested imports; the rest are ignored. Zero means
	// DefaultMaxImports; a negative value means no limit, for trusted
	// sheets only: sheets that each import a few new URLs then make
	// Loader calls exponential in the import depth (up to 16 levels).
	MaxImports int
	// Supports answers the font-tech() and font-format() functions of
	// @supports conditions; when nil they are false.
	Supports func(fn string, args []css.Value) bool
	// Compute, if set, computes specified values (see [ComputeFunc]).
	Compute ComputeFunc
	// EnvVar, if set, supplies env() variables. Without it, or when it
	// reports false, the safe-area-* and keyboard-inset-* variables are
	// 0px and others are missing.
	EnvVar func(name string) ([]css.Value, bool)

	reg *property.Registry

	mu         sync.Mutex
	env        *media.Env
	sheets     []*sheetState
	idx        *index
	registered map[string]*Registration
	initial    sync.Map // property name -> []css.Value
	allOnce    sync.Once
	all        []string
}

// sheetState is an added sheet and its compiled rules.
type sheetState struct {
	s     *Sheet
	nodes []*node
	done  bool
	gen   int // bumped by Update, so Load does not install a stale compile
}

// New returns a cascade that knows the properties of r, or of
// [property.Standard] when r is nil. Media queries are evaluated
// against a 1024x768 screen until [Cascade.SetEnv] says otherwise.
func New(r *property.Registry) *Cascade {
	if r == nil {
		r = property.Standard()
	}
	return &Cascade{reg: r, env: media.Screen(1024, 768)}
}

// Registry returns the property registry the cascade validates
// declarations against.
func (c *Cascade) Registry() *property.Registry { return c.reg }

// Add appends sheets to the cascade. Within an origin, later sheets
// come later in the order of appearance.
func (c *Cascade) Add(sheets ...*Sheet) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range sheets {
		c.sheets = append(c.sheets, &sheetState{s: s})
	}
	c.idx = nil
}

// Remove takes a sheet out of the cascade.
func (c *Cascade) Remove(s *Sheet) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, st := range c.sheets {
		if st.s == s {
			c.sheets = append(c.sheets[:i], c.sheets[i+1:]...)
			break
		}
	}
	c.idx = nil
}

// Sheets returns the sheets in the cascade, in order.
func (c *Cascade) Sheets() []*Sheet {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*Sheet, len(c.sheets))
	for i, st := range c.sheets {
		out[i] = st.s
	}
	return out
}

// Update tells the cascade that a sheet's fields or rules changed, or,
// with no arguments, that something every sheet depends on did (the
// Loader, the ImportLoader, the Supports hook).
func (c *Cascade) Update(sheets ...*Sheet) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, st := range c.sheets {
		if len(sheets) == 0 {
			st.done = false
			st.gen++
			continue
		}
		for _, s := range sheets {
			if st.s == s {
				st.done = false
				st.gen++
			}
		}
	}
	c.idx = nil
}

// SetEnv sets the media environment that @media rules and sheet media
// lists are evaluated against, such as a new viewport size. Styles
// computed earlier are not changed.
func (c *Cascade) SetEnv(env *media.Env) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if env == nil {
		env = media.Screen(1024, 768)
	}
	c.env = env
	c.idx = nil
}

// Env returns the media environment.
func (c *Cascade) Env() *media.Env {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.env
}

// A Registration registers a custom property, as CSS.registerProperty()
// and @property do: values are checked against Syntax, and the property
// inherits or not and has an initial value like a standard property.
type Registration struct {
	// Name is the custom property name, starting with "--".
	Name string
	// Syntax is a CSS value definition ("<length>", "<color>+",
	// "auto | <percentage>"), or "*" for any value.
	Syntax string
	// Inherits tells whether the property inherits.
	Inherits bool
	// Initial is the initial value. It is required unless Syntax is
	// "*", and must match Syntax.
	Initial []css.Value

	syntax *property.Syntax
}

// ErrRegistration reports an invalid property registration.
var ErrRegistration = errors.New("cascade: invalid property registration")

// RegisterProperty registers a custom property. Registrations made this
// way take precedence over @property rules for the same name.
func (c *Cascade) RegisterProperty(r Registration) error {
	reg, err := c.checkRegistration(r)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.registered == nil {
		c.registered = map[string]*Registration{}
	}
	c.registered[r.Name] = reg
	c.idx = nil
	return nil
}

// checkRegistration validates a registration and parses its syntax.
func (c *Cascade) checkRegistration(r Registration) (*Registration, error) {
	if !strings.HasPrefix(r.Name, "--") {
		return nil, ErrRegistration
	}
	r.Initial = trim(r.Initial)
	syn := strings.TrimSpace(r.Syntax)
	if syn == "*" {
		return &r, nil
	}
	s, err := property.ParseSyntax(syn)
	if err != nil || len(r.Initial) == 0 || hasSubstitution(r.Initial) || !c.reg.Match(s, r.Initial) {
		return nil, ErrRegistration
	}
	r.syntax = s
	return &r, nil
}

// allLonghands lists the longhands that the "all" shorthand sets:
// every longhand except direction and unicode-bidi.
func (c *Cascade) allLonghands() []string {
	c.allOnce.Do(func() {
		for _, n := range c.reg.Names() {
			p := c.reg.Lookup(n)
			if p == nil || p.Name != n || p.IsShorthand() || n == "all" || n == "direction" || n == "unicode-bidi" {
				continue
			}
			c.all = append(c.all, n)
		}
		sort.Strings(c.all)
	})
	return c.all
}

// uaInitial gives initial values that the specifications leave to the
// user agent.
var uaInitial = map[string]string{
	"font-family": "serif",
}

// initialValue returns a longhand's initial value.
func (c *Cascade) initialValue(p *property.Property) []css.Value {
	if v, ok := c.initial.Load(p.Name); ok {
		return v.([]css.Value)
	}
	src := p.Initial
	if s, ok := uaInitial[p.Name]; ok {
		src = s
	}
	v := trim(css.ParseComponentValues(src))
	if !c.reg.Valid(p.Name, v) {
		v = nil
	}
	c.initial.Store(p.Name, v)
	return v
}

// index is the cascade's rules, compiled and bucketed for one media
// environment.
type index struct {
	buckets map[string]*bucket // by pseudo-element key ("" for elements)
	atRules map[string][]*AtRule
	props   map[string]*Registration
	order   int

	memo substMemo
}

// bucket groups rules by the most selective part of their subject
// compound, so that only plausible rules are matched against an
// element.
type bucket struct {
	id, class, tag map[string][]*entry
	any            []*entry
}

// entry is one complex selector of a style rule.
type entry struct {
	sel    *selector.Complex
	spec   selector.Specificity
	origin Origin
	layer  *layer
	order  int
	node   *node
	hint   bool // from a Hints sheet
}

// layer is a node of an origin's layer tree.
type layer struct {
	name     string // full dotted name, "" for the unlayered root
	children []*layer
	byName   map[string]*layer
	rank     int
}

func (l *layer) child(name string, anon bool) *layer {
	if !anon {
		if c := l.byName[name]; c != nil {
			return c
		}
	}
	full := name
	if anon {
		full = "<anonymous>"
	}
	if l.name != "" {
		full = l.name + "." + full
	}
	c := &layer{name: full}
	l.children = append(l.children, c)
	if !anon {
		if l.byName == nil {
			l.byName = map[string]*layer{}
		}
		l.byName[name] = c
	}
	return c
}

// rankLayers numbers layers in post-order, so that sublayers come
// before their parent's own rules and the unlayered root comes last.
func rankLayers(l *layer, n *int) {
	for _, c := range l.children {
		rankLayers(c, n)
	}
	l.rank = *n
	*n++
}

// An AtRule is an at-rule other than the ones the cascade applies
// itself (@media, @supports, @layer, @import, @namespace), such as
// @font-face, @keyframes, @counter-style or @page, with where it comes
// from.
type AtRule struct {
	Rule   *css.Rule
	Sheet  *Sheet
	Origin Origin
	// Layer is the dotted name of the cascade layer the rule is in, ""
	// when unlayered.
	Layer string

	layer *layer
	order int
}

// Load compiles every sheet added since the last compile, fetching
// the sheets their @import rules name through ImportLoader (with ctx)
// or Loader. Call it after Add (or Update) and before Style, so that
// Style does not wait on loaders: Style compiles any sheet still
// uncompiled itself. The Cascade's lock is not held while loading.
//
// If ctx is done before every sheet is compiled, Load returns an error
// wrapping ctx.Err(); the sheets it did not finish stay uncompiled and
// are compiled on the next Load or, without cancellation, on the next
// Style. Load is safe to call from several goroutines.
func (c *Cascade) Load(ctx context.Context) error {
	type pending struct {
		st  *sheetState
		gen int
	}
	c.mu.Lock()
	var todo []pending
	for _, st := range c.sheets {
		if !st.done {
			todo = append(todo, pending{st, st.gen})
		}
	}
	c.mu.Unlock()
	for _, p := range todo {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("cascade: load: %w", err)
		}
		nodes, ok := c.compileSheet(ctx, p.st.s)
		if !ok {
			return fmt.Errorf("cascade: load: %w", ctx.Err())
		}
		c.mu.Lock()
		if !p.st.done && p.st.gen == p.gen {
			p.st.nodes, p.st.done = nodes, true
			c.idx = nil
		}
		c.mu.Unlock()
	}
	return nil
}

// index returns the current index, building it if needed.
func (c *Cascade) index() *index {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.idx != nil {
		return c.idx
	}
	idx := &index{buckets: map[string]*bucket{}, atRules: map[string][]*AtRule{}, props: map[string]*Registration{}}
	var roots [3]*layer
	for i := range roots {
		roots[i] = &layer{}
	}
	for _, st := range c.sheets {
		if !st.done {
			st.nodes, _ = c.compileSheet(context.Background(), st.s)
			st.done = true
		}
		s := st.s
		if s.Disabled || int(s.Origin) >= len(roots) || (len(s.Media) > 0 && !s.Media.Match(c.env)) {
			continue
		}
		origin := s.Origin
		if s.Hints {
			origin = Author
		}
		c.walk(idx, st.nodes, origin, roots[origin], s.Hints)
	}
	for _, r := range roots {
		n := 0
		rankLayers(r, &n)
	}
	for _, list := range idx.atRules {
		sort.SliceStable(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.Origin != b.Origin {
				return a.Origin < b.Origin
			}
			if a.layer.rank != b.layer.rank {
				return a.layer.rank < b.layer.rank
			}
			return a.order < b.order
		})
	}
	for name, r := range c.registered {
		idx.props[name] = r
	}
	c.idx = idx
	return idx
}

// walk adds compiled nodes to the index.
func (c *Cascade) walk(idx *index, nodes []*node, origin Origin, cur *layer, hint bool) {
	for _, n := range nodes {
		switch n.kind {
		case nStyle:
			idx.order++
			if len(n.decls) == 0 {
				continue
			}
			for _, cx := range n.sel {
				idx.add(&entry{sel: cx, spec: cx.Specificity(), origin: origin, layer: cur, order: idx.order, node: n, hint: hint})
			}
		case nGroup:
			if len(n.media) > 0 && !n.media.Match(c.env) {
				continue
			}
			l := cur
			if n.layer != nil {
				if n.layer.anon {
					l = l.child("", true)
				} else {
					for _, p := range n.layer.path {
						l = l.child(p, false)
					}
				}
			}
			c.walk(idx, n.children, origin, l, hint)
		case nLayerDef:
			for _, path := range n.layers {
				l := cur
				for _, p := range path {
					l = l.child(p, false)
				}
			}
		case nProperty:
			if r := c.propertyRule(n.rule); r != nil && c.registered[r.Name] == nil {
				idx.props[r.Name] = r
			}
		case nAt:
			idx.order++
			name := strings.ToLower(n.rule.Name)
			idx.atRules[name] = append(idx.atRules[name], &AtRule{Rule: n.rule, Sheet: n.sheet, Origin: origin, Layer: cur.name, layer: cur, order: idx.order})
		}
	}
}

// propertyRule reads an @property rule.
func (c *Cascade) propertyRule(r *css.Rule) *Registration {
	vs := trim(r.Prelude)
	if len(vs) != 1 || vs[0].Type != css.Ident || !strings.HasPrefix(vs[0].Value, "--") {
		return nil
	}
	reg := Registration{Name: vs[0].Value}
	var haveSyntax, haveInherits bool
	for _, d := range r.Decls {
		v := trim(d.Value)
		switch strings.ToLower(d.Name) {
		case "syntax":
			if len(v) != 1 || v[0].Type != css.String {
				return nil
			}
			reg.Syntax, haveSyntax = v[0].Value, true
		case "inherits":
			switch {
			case len(v) == 1 && isIdent(v[0], "true"):
				reg.Inherits = true
			case len(v) == 1 && isIdent(v[0], "false"):
				reg.Inherits = false
			default:
				return nil
			}
			haveInherits = true
		case "initial-value":
			reg.Initial = v
		}
	}
	if !haveSyntax || !haveInherits {
		return nil
	}
	out, err := c.checkRegistration(reg)
	if err != nil {
		return nil
	}
	return out
}

// add puts an entry in its bucket.
func (idx *index) add(e *entry) {
	key := pseudoKey(e.sel.PseudoElement, e.sel.PseudoArgs)
	b := idx.buckets[key]
	if b == nil {
		b = &bucket{id: map[string][]*entry{}, class: map[string][]*entry{}, tag: map[string][]*entry{}}
		idx.buckets[key] = b
	}
	subject := e.sel.Compounds[len(e.sel.Compounds)-1]
	for _, s := range subject.Simples {
		if s.Kind == selector.ID {
			k := strings.ToLower(s.Name)
			b.id[k] = append(b.id[k], e)
			return
		}
	}
	for _, s := range subject.Simples {
		if s.Kind == selector.Class {
			k := strings.ToLower(s.Name)
			b.class[k] = append(b.class[k], e)
			return
		}
	}
	if subject.Type != "" && subject.Type != "*" {
		k := strings.ToLower(subject.Type)
		b.tag[k] = append(b.tag[k], e)
		return
	}
	b.any = append(b.any, e)
}

// pseudoKey names a pseudo-element with its arguments.
func pseudoKey(name string, args []css.Value) string {
	if len(args) == 0 {
		return name
	}
	return name + "(" + css.Serialize(trim(args)) + ")"
}

// normalizePseudo turns "::before", "before" or "::part(x)" into a
// pseudoKey.
func normalizePseudo(s string) string {
	s = strings.TrimLeft(strings.TrimSpace(s), ":")
	if s == "" {
		return ""
	}
	if i := strings.IndexByte(s, '('); i >= 0 && strings.HasSuffix(s, ")") {
		return pseudoKey(strings.ToLower(s[:i]), css.ParseComponentValues(s[i+1:len(s)-1]))
	}
	return strings.ToLower(s)
}

// candidates returns the entries that may match e.
func (b *bucket) candidates(e selector.Element, fn func(*entry)) {
	var id string
	var classes []string
	e.EachAttr(func(ns, name, value string) bool {
		if ns != "" {
			return true
		}
		switch name {
		case "id":
			id = value
		case "class":
			classes = strings.Fields(value)
		}
		return true
	})
	if id != "" {
		for _, x := range b.id[strings.ToLower(id)] {
			fn(x)
		}
	}
	seen := map[string]bool{}
	for _, c := range classes {
		k := strings.ToLower(c)
		if seen[k] {
			continue
		}
		seen[k] = true
		for _, x := range b.class[k] {
			fn(x)
		}
	}
	for _, x := range b.tag[strings.ToLower(e.LocalName())] {
		fn(x)
	}
	for _, x := range b.any {
		fn(x)
	}
}

// AtRules returns the at-rules with the given name ("font-face",
// "keyframes") whose conditions hold, in cascade order: by origin, then
// layer, then order of appearance, so that when several define the
// same thing (two @keyframes with one name) the later one wins.
func (c *Cascade) AtRules(name string) []*AtRule {
	return c.index().atRules[strings.ToLower(name)]
}

// Registered returns the registration of a custom property, from
// [Cascade.RegisterProperty] or an @property rule, or nil.
func (c *Cascade) Registered(name string) *Registration {
	return c.index().props[name]
}
