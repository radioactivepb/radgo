package selector

import (
	"errors"
	"strings"

	"git.radon.win/radon/radgo/radlib/web/css"
)

// A List is a selector list: "a, b > c". It matches an element when any
// of its complex selectors does.
type List []*Complex

// Combinator joins the compounds of a complex selector.
type Combinator uint8

// Combinators. NoCombinator marks the absence of a leading combinator
// on a relative selector.
const (
	NoCombinator      Combinator = iota
	Descendant                   // whitespace
	Child                        // >
	NextSibling                  // +
	SubsequentSibling            // ~
)

// String returns the combinator as written between compounds: " ",
// " > ", " + " or " ~ ".
func (c Combinator) String() string {
	return [...]string{"", " ", " > ", " + ", " ~ "}[c]
}

// A Complex selector is a chain of compound selectors joined by
// combinators, optionally ending in a pseudo-element.
type Complex struct {
	// Compounds run left to right; Combinators[i] joins Compounds[i]
	// and Compounds[i+1].
	Compounds   []Compound
	Combinators []Combinator
	// Leading is the combinator that starts a relative selector, as in
	// :has(> img) or a nested rule "> .child".
	Leading Combinator
	// PseudoElement names a pseudo-element the selector targets
	// ("before", "marker", "part"), lowercase, or "" for the element
	// itself. PseudoArgs holds its arguments (::part(), ::slotted(),
	// ::highlight()).
	PseudoElement string
	PseudoArgs    []css.Value
	// PseudoState lists user-action pseudo-classes that follow the
	// pseudo-element (::before:hover).
	PseudoState []Simple
}

// A Compound selector is a type selector and subclass selectors with
// no combinator between them: "svg|rect.a[b]:hover".
type Compound struct {
	// Type is the element type (local name) as written, "*" for the
	// universal selector, or "" when the compound has no type selector.
	// "*" and "" match any element.
	Type string
	// Namespace constrains the element's namespace: AnyNamespace,
	// NoNamespace (written "|E") or a namespace URI.
	Namespace string
	// Prefix is the namespace prefix as written ("svg" in "svg|rect",
	// "*" in "*|rect"), or "". It is used only for serialization.
	Prefix string
	// Simples are the subclass selectors (and "&"), in order.
	Simples []Simple
}

// Namespace constraint values for [Compound.Namespace] and
// [Simple.Namespace].
const (
	// AnyNamespace matches every namespace: "*|E", or no prefix when
	// there is no default namespace.
	AnyNamespace = "*"
	// NoNamespace matches only elements or attributes without one:
	// "|E".
	NoNamespace = ""
)

// SimpleKind tells the kinds of [Simple] apart.
type SimpleKind uint8

// Simple selector kinds.
const (
	ID          SimpleKind = iota // #name
	Class                         // .name
	Attribute                     // [name op "value" flag]
	PseudoClass                   // :name or :name(args)
	Nesting                       // &, the parent rule's selector
)

// AttrOp is the operator of an attribute selector.
type AttrOp uint8

// Attribute selector operators.
const (
	AttrExists   AttrOp = iota // [a]
	AttrEquals                 // [a=v]
	AttrIncludes               // [a~=v]
	AttrDash                   // [a|=v]
	AttrPrefix                 // [a^=v]
	AttrSuffix                 // [a$=v]
	AttrContains               // [a*=v]
)

var attrOpText = [...]string{"", "=", "~=", "|=", "^=", "$=", "*="}

// A Simple is one subclass selector.
type Simple struct {
	Kind SimpleKind
	// Name is the id, class, attribute local name or pseudo-class name
	// (pseudo-class names are lowercase).
	Name string
	// Namespace is an attribute selector's namespace constraint, and
	// Prefix its prefix as written (for serialization).
	Namespace string
	Prefix    string
	// Op, Value and Flag describe an attribute selector; Flag is 'i',
	// 's' or 0.
	Op    AttrOp
	Value string
	Flag  byte
	// Args holds the selector list argument of :is(), :where(),
	// :not(), :has() and :nth-child(... of S).
	Args List
	// A and B are the An+B of the :nth-* pseudo-classes.
	A, B int
	// Raw holds the arguments of other functional pseudo-classes, such
	// as :lang() and :dir(), for the matcher.
	Raw []css.Value
	// Parent is the selector "&" stands for (nil at the top level,
	// where it means :scope).
	Parent List
}

// Errors from parsing.
var (
	ErrSyntax  = errors.New("selector: invalid selector")
	ErrUnknown = errors.New("selector: unknown pseudo-class or pseudo-element")
	ErrPrefix  = errors.New("selector: undeclared namespace prefix")
)

// Options control parsing.
type Options struct {
	// Namespaces maps @namespace prefixes to URIs.
	Namespaces map[string]string
	// DefaultNamespace is the @namespace default, if any: type
	// selectors without a prefix only match it.
	DefaultNamespace string
	// Parent is the selector of the enclosing style rule, for CSS
	// Nesting: "&" refers to it, and selectors without "&" are relative
	// to it ("> b" means "& > b", "b" means "& b").
	Parent List
	// Relative allows selectors to start with a combinator, as in a
	// nested rule. It is implied when Parent is set.
	Relative bool
	// PseudoClasses lists extra pseudo-class names to accept (lowercase,
	// with "(" appended for functional ones); the Context's PseudoClass
	// hook matches them.
	PseudoClasses []string
}

// Parse parses a selector list from text, as querySelectorAll() does.
func Parse(s string, opts *Options) (List, error) {
	return ParseValues(css.ParseComponentValues(s), opts)
}

// MustParse is Parse that panics on error, for selector constants.
func MustParse(s string) List {
	l, err := Parse(s, nil)
	if err != nil {
		panic(err)
	}
	return l
}

// ParseValues parses a selector list from component values, such as a
// style rule's prelude.
func ParseValues(vs []css.Value, opts *Options) (List, error) {
	if opts == nil {
		opts = &Options{}
	}
	p := &parser{opts: opts}
	return p.list(vs, opts.Relative || opts.Parent != nil, false, true)
}

type parser struct {
	opts     *Options
	depth    int
	nthDepth int // nesting of :nth-child(... of S)
}

// maxNthDepth bounds :nth-child(An+B of S) nesting. Matching memoizes
// the counts (see matchMemo), so the cost no longer grows with the
// depth; the bound only keeps such selectors reasonable.
const maxNthDepth = 3

const maxDepth = 64

// list parses a comma-separated selector list. With forgiving set,
// invalid items are dropped instead of failing the list (:is, :where).
// nest applies the nesting rule (implicit "&") to items.
func (p *parser) list(vs []css.Value, relative, forgiving, nest bool) (List, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, ErrSyntax
	}
	var l List
	for _, g := range css.SplitCommas(vs) {
		c, err := p.complex(css.TrimWhitespace(g), relative)
		if err == nil && !nest && c.PseudoElement != "" {
			err = ErrSyntax // no pseudo-elements inside :is(), :not(), :has()
		}
		if err != nil {
			if forgiving {
				continue
			}
			return nil, err
		}
		if nest && p.opts.Parent != nil && !c.hasNesting() {
			c.prependNesting(p.opts.Parent)
		}
		l = append(l, c)
	}
	if len(l) == 0 && !forgiving {
		return nil, ErrSyntax
	}
	return l, nil
}

func (c *Complex) hasNesting() bool {
	for _, cp := range c.Compounds {
		for _, s := range cp.Simples {
			if s.Kind == Nesting || (s.Args != nil && s.Args.hasNesting()) {
				return true
			}
		}
	}
	return false
}

func (l List) hasNesting() bool {
	for _, c := range l {
		if c.hasNesting() {
			return true
		}
	}
	return false
}

// prependNesting turns a relative selector into "& <combinator> ...".
func (c *Complex) prependNesting(parent List) {
	comb := c.Leading
	if comb == NoCombinator {
		comb = Descendant
	}
	c.Leading = NoCombinator
	amp := Compound{Namespace: AnyNamespace, Simples: []Simple{{Kind: Nesting, Parent: parent}}}
	c.Compounds = append([]Compound{amp}, c.Compounds...)
	c.Combinators = append([]Combinator{comb}, c.Combinators...)
}

// complex parses one complex selector from trimmed values.
func (p *parser) complex(vs []css.Value, relative bool) (*Complex, error) {
	c := &Complex{}
	i := 0
	if comb, n := combinatorAt(vs, 0); comb != NoCombinator && comb != Descendant {
		if !relative {
			return nil, ErrSyntax
		}
		c.Leading = comb
		i = n
		for i < len(vs) && vs[i].Type == css.Whitespace {
			i++
		}
	}
	for {
		cp, n, err := p.compound(vs[i:], c)
		if err != nil {
			return nil, err
		}
		i += n
		c.Compounds = append(c.Compounds, cp)
		if i >= len(vs) {
			break
		}
		if c.PseudoElement != "" {
			return nil, ErrSyntax // nothing may follow a pseudo-element
		}
		comb, n2 := combinatorAt(vs, i)
		if comb == NoCombinator {
			return nil, ErrSyntax
		}
		i = n2
		for i < len(vs) && vs[i].Type == css.Whitespace {
			i++
		}
		if i >= len(vs) {
			return nil, ErrSyntax
		}
		c.Combinators = append(c.Combinators, comb)
	}
	return c, nil
}

// combinatorAt reads a combinator (with surrounding whitespace) at i and
// returns it with the index after it.
func combinatorAt(vs []css.Value, i int) (Combinator, int) {
	ws := false
	for i < len(vs) && vs[i].Type == css.Whitespace {
		ws = true
		i++
	}
	if i < len(vs) && vs[i].Type == css.Delim {
		switch vs[i].Value {
		case ">":
			return Child, i + 1
		case "+":
			return NextSibling, i + 1
		case "~":
			return SubsequentSibling, i + 1
		}
	}
	if ws {
		return Descendant, i
	}
	return NoCombinator, i
}

// compound parses a compound selector and returns how many values it
// used. Pseudo-elements are recorded on c.
func (p *parser) compound(vs []css.Value, c *Complex) (Compound, int, error) {
	cp := Compound{Namespace: AnyNamespace}
	if p.opts.DefaultNamespace != "" {
		cp.Namespace = p.opts.DefaultNamespace
	}
	i := 0
	// Type selector or universal, with an optional namespace prefix.
	if n, typ, ns, prefix, ok, err := p.typeSelector(vs); err != nil {
		return cp, 0, err
	} else if ok {
		cp.Type, cp.Namespace, cp.Prefix = typ, ns, prefix
		i = n
	}
	start := i
	for i < len(vs) {
		v := vs[i]
		switch {
		case v.Type == css.Hash:
			if !v.HashID || c.PseudoElement != "" {
				return cp, 0, ErrSyntax
			}
			cp.Simples = append(cp.Simples, Simple{Kind: ID, Name: v.Value})
			i++
		case v.IsDelim('.'):
			if i+1 >= len(vs) || vs[i+1].Type != css.Ident || c.PseudoElement != "" {
				return cp, 0, ErrSyntax
			}
			cp.Simples = append(cp.Simples, Simple{Kind: Class, Name: vs[i+1].Value})
			i += 2
		case v.IsDelim('&'):
			if c.PseudoElement != "" {
				return cp, 0, ErrSyntax
			}
			cp.Simples = append(cp.Simples, Simple{Kind: Nesting, Parent: p.opts.Parent})
			i++
		case v.Type == css.LeftBracket:
			if c.PseudoElement != "" {
				return cp, 0, ErrSyntax
			}
			s, err := p.attribute(v.Children)
			if err != nil {
				return cp, 0, err
			}
			cp.Simples = append(cp.Simples, s)
			i++
		case v.Type == css.Colon:
			if i+1 < len(vs) && vs[i+1].Type == css.Colon {
				if c.PseudoElement != "" || i+2 >= len(vs) {
					return cp, 0, ErrSyntax
				}
				if err := p.pseudoElement(vs[i+2], c); err != nil {
					return cp, 0, err
				}
				i += 3
				continue
			}
			if i+1 >= len(vs) {
				return cp, 0, ErrSyntax
			}
			name := vs[i+1]
			// Legacy single-colon pseudo-elements.
			if name.Type == css.Ident && c.PseudoElement == "" {
				switch low := strings.ToLower(name.Value); low {
				case "before", "after", "first-line", "first-letter":
					c.PseudoElement = low
					i += 2
					continue
				}
			}
			s, err := p.pseudoClass(name)
			if err != nil {
				return cp, 0, err
			}
			if c.PseudoElement != "" {
				if !allowedAfterPseudoElement(c.PseudoElement, s.Name) {
					return cp, 0, ErrSyntax
				}
				c.PseudoState = append(c.PseudoState, s)
			} else {
				cp.Simples = append(cp.Simples, s)
			}
			i += 2
		default:
			if i == 0 {
				return cp, 0, ErrSyntax
			}
			if v.Type != css.Whitespace && v.Type != css.Delim {
				return cp, 0, ErrSyntax
			}
			return cp, i, nil
		}
	}
	if i == 0 && start == 0 {
		return cp, 0, ErrSyntax
	}
	return cp, i, nil
}

// allowedAfterPseudoElement reports whether a pseudo-class may follow
// the pseudo-element. Selectors 4 allows user-action pseudo-classes
// after any pseudo-element; like Chrome, only ::part() takes them here.
func allowedAfterPseudoElement(pseudo, name string) bool {
	if pseudo != "part" {
		return false
	}
	switch name {
	case "hover", "active", "focus", "focus-visible", "focus-within", "state":
		return true
	}
	return false
}

// typeSelector reads [prefix|](name|*) at the start of vs.
func (p *parser) typeSelector(vs []css.Value) (n int, typ, ns, prefix string, ok bool, err error) {
	isName := func(v css.Value) bool { return v.Type == css.Ident || v.IsDelim('*') }
	nameOf := func(v css.Value) string {
		if v.Type == css.Ident {
			return v.Value
		}
		return "*"
	}
	// "|name" (no namespace)
	if len(vs) >= 2 && vs[0].IsDelim('|') && isName(vs[1]) {
		return 2, nameOf(vs[1]), NoNamespace, "", true, nil
	}
	if len(vs) == 0 || !isName(vs[0]) {
		return 0, "", "", "", false, nil
	}
	// "prefix|name" or "*|name"
	if len(vs) >= 3 && vs[1].IsDelim('|') && isName(vs[2]) {
		if vs[0].IsDelim('*') {
			if p.opts.DefaultNamespace == "" {
				return 3, nameOf(vs[2]), AnyNamespace, "", true, nil
			}
			return 3, nameOf(vs[2]), AnyNamespace, "*", true, nil
		}
		uri, found := p.opts.Namespaces[vs[0].Value]
		if !found {
			return 0, "", "", "", false, ErrPrefix
		}
		return 3, nameOf(vs[2]), uri, vs[0].Value, true, nil
	}
	ns = AnyNamespace
	if p.opts.DefaultNamespace != "" {
		ns = p.opts.DefaultNamespace
	}
	return 1, nameOf(vs[0]), ns, "", true, nil
}

func (p *parser) attribute(vs []css.Value) (Simple, error) {
	s := Simple{Kind: Attribute, Namespace: NoNamespace}
	vs = css.TrimWhitespace(vs)
	i := 0
	switch {
	case len(vs) >= 3 && vs[0].IsDelim('|') && vs[1].Type == css.Ident && !vs[2].IsDelim('='):
		// "[|a]" no namespace; guard against "[|=x]" handled below.
		s.Name, i = vs[1].Value, 2
	case len(vs) >= 2 && vs[0].IsDelim('|') && vs[1].Type == css.Ident:
		s.Name, i = vs[1].Value, 2
	case len(vs) >= 3 && (vs[0].Type == css.Ident || vs[0].IsDelim('*')) && vs[1].IsDelim('|') && vs[2].Type == css.Ident:
		s.Prefix = vs[0].Value
		if vs[0].IsDelim('*') {
			s.Namespace = AnyNamespace
		} else {
			uri, ok := p.opts.Namespaces[vs[0].Value]
			if !ok {
				return s, ErrPrefix
			}
			s.Namespace = uri
		}
		s.Name, i = vs[2].Value, 3
	case len(vs) >= 1 && vs[0].Type == css.Ident:
		s.Name, i = vs[0].Value, 1
	default:
		return s, ErrSyntax
	}
	for i < len(vs) && vs[i].Type == css.Whitespace {
		i++
	}
	if i == len(vs) {
		return s, nil
	}
	// Operator: "=" or one of ~ | ^ $ * followed by "=".
	switch {
	case vs[i].IsDelim('='):
		s.Op = AttrEquals
		i++
	case i+1 < len(vs) && vs[i+1].IsDelim('=') && vs[i].Type == css.Delim:
		switch vs[i].Value {
		case "~":
			s.Op = AttrIncludes
		case "|":
			s.Op = AttrDash
		case "^":
			s.Op = AttrPrefix
		case "$":
			s.Op = AttrSuffix
		case "*":
			s.Op = AttrContains
		default:
			return s, ErrSyntax
		}
		i += 2
	default:
		return s, ErrSyntax
	}
	for i < len(vs) && vs[i].Type == css.Whitespace {
		i++
	}
	if i >= len(vs) || (vs[i].Type != css.Ident && vs[i].Type != css.String) {
		return s, ErrSyntax
	}
	s.Value = vs[i].Value
	i++
	for i < len(vs) && vs[i].Type == css.Whitespace {
		i++
	}
	if i < len(vs) {
		if vs[i].Type != css.Ident {
			return s, ErrSyntax
		}
		switch strings.ToLower(vs[i].Value) {
		case "i":
			s.Flag = 'i'
		case "s":
			s.Flag = 's'
		default:
			return s, ErrSyntax
		}
		i++
		for i < len(vs) && vs[i].Type == css.Whitespace {
			i++
		}
		if i < len(vs) {
			return s, ErrSyntax
		}
	}
	return s, nil
}

// Pseudo-classes this package matches itself, or delegates to the
// Context hook. Functional ones end in "(".
var knownPseudoClasses = map[string]bool{
	"root": true, "empty": true, "first-child": true, "last-child": true, "only-child": true,
	"first-of-type": true, "last-of-type": true, "only-of-type": true, "scope": true,
	"nth-child(": true, "nth-last-child(": true, "nth-of-type(": true, "nth-last-of-type(": true,
	"is(": true, "where(": true, "not(": true, "has(": true, "-webkit-any(": true, "lang(": true, "dir(": true, "state(": true,
	// Element state, matched by the Context hook (or the HTML defaults).
	"link": true, "any-link": true, "visited": true, "local-link": true, "target": true,
	"target-within": true, "hover": true, "active": true, "focus": true, "focus-visible": true,
	"focus-within": true, "enabled": true, "disabled": true, "read-only": true,
	"read-write": true, "placeholder-shown": true, "default": true, "checked": true,
	"indeterminate": true, "valid": true, "invalid": true, "in-range": true,
	"out-of-range": true, "required": true, "optional": true, "user-valid": true,
	"user-invalid": true, "defined": true, "autofill": true, "modal": true,
	"fullscreen": true, "popover-open": true, "open": true,
	"playing": true, "paused": true, "seeking": true, "buffering": true, "stalled": true,
	"muted": true, "volume-locked": true, "picture-in-picture": true, "blank": true,
	"current": true, "past": true, "future": true, "host": true, "host(": true,
	"host-context(": true, "heading": true, "heading(": true,
}

var knownPseudoElements = map[string]bool{
	"before": true, "after": true, "first-line": true, "first-letter": true, "marker": true,
	"placeholder": true, "selection": true, "backdrop": true, "file-selector-button": true,
	"target-text": true, "spelling-error": true, "grammar-error": true, "cue": true,
	"details-content": true, "picker-icon": true, "checkmark": true, "column": true,
	"scroll-marker": true, "scroll-marker-group": true, "view-transition": true,
	"part(": true, "slotted(": true, "highlight(": true, "cue(": true, "picker(": true,
	"view-transition-group(": true, "view-transition-image-pair(": true,
	"view-transition-old(": true, "view-transition-new(": true,
}

func (p *parser) pseudoElement(v css.Value, c *Complex) error {
	switch v.Type {
	case css.Ident:
		name := strings.ToLower(v.Value)
		// Like Chrome, accept any ::-webkit- pseudo-element (it never
		// matches) for compatibility.
		if !knownPseudoElements[name] && !strings.HasPrefix(name, "-webkit-") {
			return ErrUnknown
		}
		c.PseudoElement = name
	case css.Function:
		name := strings.ToLower(v.Value)
		if !knownPseudoElements[name+"("] {
			return ErrUnknown
		}
		args := css.TrimWhitespace(v.Children)
		if len(args) == 0 {
			return ErrSyntax
		}
		c.PseudoElement, c.PseudoArgs = name, args
	default:
		return ErrSyntax
	}
	return nil
}

func (p *parser) extra(name string) bool {
	for _, n := range p.opts.PseudoClasses {
		if n == name {
			return true
		}
	}
	return false
}

func (p *parser) pseudoClass(v css.Value) (Simple, error) {
	s := Simple{Kind: PseudoClass}
	switch v.Type {
	case css.Ident:
		s.Name = strings.ToLower(v.Value)
		if !knownPseudoClasses[s.Name] && !p.extra(s.Name) {
			return s, ErrUnknown
		}
		return s, nil
	case css.Function:
	default:
		return s, ErrSyntax
	}
	s.Name = strings.ToLower(v.Value)
	args := css.TrimWhitespace(v.Children)
	switch s.Name {
	case "is", "where", "-webkit-any":
		l, err := p.list(args, false, true, false)
		if err != nil {
			return s, err
		}
		s.Args = l
	case "not":
		l, err := p.list(args, false, false, false)
		if err != nil {
			return s, err
		}
		s.Args = l
	case "has":
		l, err := p.list(args, true, false, false)
		if err != nil {
			return s, err
		}
		for _, c := range l {
			if c.PseudoElement != "" || c.containsHas() {
				return s, ErrSyntax
			}
		}
		s.Args = l
	case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
		anb := args
		if s.Name == "nth-child" || s.Name == "nth-last-child" {
			for i := range args {
				if args[i].IsIdent("of") {
					anb = args[:i]
					if p.nthDepth >= maxNthDepth {
						return s, ErrSyntax
					}
					p.nthDepth++
					l, err := p.list(css.TrimWhitespace(args[i+1:]), false, false, false)
					p.nthDepth--
					if err != nil {
						return s, err
					}
					s.Args = l
					break
				}
			}
		}
		a, b, ok := css.ParseAnB(anb)
		if !ok {
			return s, ErrSyntax
		}
		s.A, s.B = a, b
	case "heading":
		// :heading(<integer>#): heading levels.
		if len(css.TrimWhitespace(args)) == 0 {
			return s, ErrSyntax
		}
		for _, part := range css.SplitCommas(args) {
			part = css.TrimWhitespace(part)
			if len(part) != 1 || part[0].Type != css.Number || !part[0].Integer {
				return s, ErrSyntax
			}
		}
		s.Raw = args
	case "lang", "dir", "state", "host", "host-context":
		if len(args) == 0 {
			return s, ErrSyntax
		}
		if s.Name == "dir" {
			if len(args) != 1 || args[0].Type != css.Ident {
				return s, ErrSyntax
			}
		}
		s.Raw = args
	default:
		if !p.extra(s.Name + "(") {
			return s, ErrUnknown
		}
		s.Raw = args
	}
	return s, nil
}

func (c *Complex) containsHas() bool {
	for _, cp := range c.Compounds {
		for _, s := range cp.Simples {
			if s.Name == "has" && s.Kind == PseudoClass {
				return true
			}
			for _, a := range s.Args {
				if a.containsHas() {
					return true
				}
			}
		}
	}
	return false
}
