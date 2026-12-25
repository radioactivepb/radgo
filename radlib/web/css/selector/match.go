package selector

import (
	"strings"

	"git.radon.win/radon/radgo/radlib/web/css"
)

// Element is the document tree as the matcher sees it. Implement it to
// match selectors against any tree (a widget tree, an SVG or XML DOM);
// [HTML] adapts a parsed web/html document.
//
// The navigation methods return only elements: Parent is the parent
// element (nil at the top of the tree or when the parent is a
// document), and the sibling and child methods skip text and comments.
// They must return a nil interface, not a typed nil pointer, when there
// is no such element. Element values are compared with ==, so use a
// comparable type such as a pointer.
type Element interface {
	// Parent returns the parent element, or nil.
	Parent() Element
	// FirstChild returns the first child element, or nil.
	FirstChild() Element
	// PrevSibling returns the sibling element before this one, or nil.
	PrevSibling() Element
	// NextSibling returns the sibling element after this one, or nil.
	NextSibling() Element
	// LocalName is the element's local name, as stored (HTML parsers
	// lowercase HTML element names).
	LocalName() string
	// Namespace is the element's namespace URI, or "".
	Namespace() string
	// EachAttr calls fn for each attribute, with its namespace URI ("" for
	// none), local name and value, until fn returns false.
	EachAttr(fn func(namespace, name, value string) bool)
	// IsEmpty reports whether the element has no children apart from
	// comments and processing instructions (the :empty pseudo-class).
	IsEmpty() bool
}

// StateMatcher is an optional interface for elements that match some
// pseudo-classes themselves, such as :checked or :hover. The matcher
// asks it before using its own rules, so it can also override the
// built-in structural pseudo-classes (:root, :dir()).
type StateMatcher interface {
	// MatchPseudoClass reports whether the element matches the
	// pseudo-class s, and known false if it has no opinion.
	MatchPseudoClass(s *Simple, ctx *Context) (match, known bool)
}

// Context carries what matching needs beyond the element itself. The
// zero value matches as in an XML document with no scope and no
// element state; [HTML] fills it in for HTML documents.
type Context struct {
	// Scope is the element :scope (and "&" in a top-level selector)
	// refers to. When nil, :scope means the root element.
	Scope Element
	// HTML enables the HTML document rules: type selectors and
	// attribute names match HTML elements ASCII case-insensitively, and
	// the values of some legacy attributes (type, lang, align, ...)
	// compare case-insensitively.
	HTML bool
	// Quirks makes class and ID selectors match ASCII
	// case-insensitively, as in a quirks mode document.
	Quirks bool
	// PseudoClass, if set, is asked first about every pseudo-class
	// other than the logical and nth-* ones, before the element's
	// [StateMatcher] and the built-in rules. It reports known false to
	// pass. Use it for dynamic state (:hover, :focus, :target, :visited)
	// and for custom pseudo-classes accepted with
	// [Options.PseudoClasses].
	PseudoClass func(e Element, s *Simple) (match, known bool)

	// memo, when set, caches nested selector list results for the
	// match in progress; see matchMemo.
	memo *matchMemo
}

// Match reports whether the element matches any selector in the list.
// Selectors that end in a pseudo-element never match an element; use
// [Complex.Match] to match their originating element.
func (l List) Match(e Element, ctx *Context) bool {
	if ctx == nil {
		ctx = &Context{}
	}
	if ctx.memo == nil && l.nested() {
		m := newMatchMemo(ctx)
		defer m.release()
		ctx = &m.ctx
	}
	for _, c := range l {
		if c.PseudoElement == "" && c.matchElement(e, ctx, nil) {
			return true
		}
	}
	return false
}

// Match reports whether e is the subject of the selector, ignoring a
// trailing pseudo-element: for "p::before" it reports whether e is a p
// (the originating element). A relative selector ("> p") matches when
// its leading combinator relates e to ctx.Scope.
func (c *Complex) Match(e Element, ctx *Context) bool {
	if ctx == nil {
		ctx = &Context{}
	}
	var anchor Element
	if c.Leading != NoCombinator {
		if ctx.Scope == nil {
			return false
		}
		anchor = ctx.Scope
	}
	if ctx.memo == nil && c.nested() {
		m := newMatchMemo(ctx)
		defer m.release()
		ctx = &m.ctx
	}
	return c.matchElement(e, ctx, anchor)
}

// Select calls fn for each descendant of root (not root itself) that
// matches the list, in document order, until fn returns false. It is
// querySelectorAll on an element; ctx.Scope defaults to root.
func (l List) Select(root Element, ctx *Context, fn func(Element) bool) {
	if ctx == nil {
		ctx = &Context{}
	}
	if ctx.Scope == nil {
		c := *ctx
		c.Scope = root
		ctx = &c
	}
	walk(root, func(e Element) bool {
		if l.Match(e, ctx) {
			return fn(e)
		}
		return true
	})
}

// walk visits the descendants of root in document order until fn
// returns false, and reports whether it ran to the end.
func walk(root Element, fn func(Element) bool) bool {
	e := root.FirstChild()
	for e != nil {
		if !fn(e) {
			return false
		}
		if c := e.FirstChild(); c != nil {
			e = c
			continue
		}
		for e != nil && e != root {
			if n := e.NextSibling(); n != nil {
				e = n
				break
			}
			e = e.Parent()
		}
		if e == root {
			return true
		}
	}
	return true
}

// result is the outcome of matching part of a complex selector; the
// stronger failures let combinators stop searching early (the same
// scheme as WebKit's SelectorChecker), which keeps matching linear in
// the depth for selectors like "a b c".
type result uint8

const (
	matched      result = iota
	failLocal           // try the next candidate
	failSiblings        // no earlier sibling can match: go up a level
	failAll             // no ancestor can match either
)

func (c *Complex) matchElement(e Element, ctx *Context, anchor Element) bool {
	if len(c.Compounds) == 0 {
		return false
	}
	return c.match(len(c.Compounds)-1, e, ctx, anchor) == matched
}

func (c *Complex) match(i int, e Element, ctx *Context, anchor Element) result {
	if !c.Compounds[i].match(e, ctx) {
		return failLocal
	}
	var comb Combinator
	if i == 0 {
		if anchor == nil {
			return matched
		}
		return relates(c.Leading, anchor, e)
	}
	comb = c.Combinators[i-1]
	switch comb {
	case Descendant:
		for p := e.Parent(); p != nil; p = p.Parent() {
			if r := c.match(i-1, p, ctx, anchor); r == matched || r == failAll {
				return r
			}
		}
		return failAll
	case Child:
		p := e.Parent()
		if p == nil {
			return failAll
		}
		return c.match(i-1, p, ctx, anchor)
	case NextSibling:
		s := e.PrevSibling()
		if s == nil {
			return failSiblings
		}
		return c.match(i-1, s, ctx, anchor)
	case SubsequentSibling:
		for s := e.PrevSibling(); s != nil; s = s.PrevSibling() {
			if anchor != nil && s == anchor {
				// Relative selector (:has): nothing from the anchor
				// back can be after it, so the earlier siblings are
				// no use. Scanning them made "li:has(~ li ~ li)"
				// cubic in the number of siblings.
				return failSiblings
			}
			if r := c.match(i-1, s, ctx, anchor); r != failLocal {
				return r
			}
		}
		return failSiblings
	}
	return failAll
}

// relates checks the leading combinator of a relative selector: whether
// e stands in relation comb to anchor.
func relates(comb Combinator, anchor, e Element) result {
	switch comb {
	case Child:
		if e.Parent() == anchor {
			return matched
		}
	case Descendant, NoCombinator:
		for p := e.Parent(); p != nil; p = p.Parent() {
			if p == anchor {
				return matched
			}
		}
		return failAll
	case NextSibling:
		if e.PrevSibling() == anchor {
			return matched
		}
	case SubsequentSibling:
		for s := e.PrevSibling(); s != nil; s = s.PrevSibling() {
			if s == anchor {
				return matched
			}
		}
	}
	return failLocal
}

func (cp *Compound) match(e Element, ctx *Context) bool {
	if cp.Type != "" && cp.Type != "*" {
		name := e.LocalName()
		if ctx.HTML && e.Namespace() == htmlNS {
			if !asciiEqualFold(cp.Type, name) {
				return false
			}
		} else if cp.Type != name {
			return false
		}
	}
	if cp.Namespace != AnyNamespace && cp.Namespace != e.Namespace() {
		return false
	}
	for i := range cp.Simples {
		if !cp.Simples[i].match(e, ctx) {
			return false
		}
	}
	return true
}

const htmlNS = "http://www.w3.org/1999/xhtml"

func (s *Simple) match(e Element, ctx *Context) bool {
	switch s.Kind {
	case ID:
		id, ok := attr(e, "", "id")
		if !ok {
			return false
		}
		if ctx.Quirks {
			return asciiEqualFold(id, s.Name)
		}
		return id == s.Name
	case Class:
		cls, ok := attr(e, "", "class")
		return ok && hasToken(cls, s.Name, ctx.Quirks)
	case Attribute:
		return s.matchAttr(e, ctx)
	case Nesting:
		if s.Parent == nil {
			return isScope(e, ctx)
		}
		return s.Parent.matchNested(e, ctx)
	case PseudoClass:
		return s.matchPseudo(e, ctx)
	}
	return false
}

// matchAny is List.Match without the pseudo-element rule's allocation
// of a default context.
func (l List) matchAny(e Element, ctx *Context) bool {
	for _, c := range l {
		if c.PseudoElement == "" && c.matchElement(e, ctx, nil) {
			return true
		}
	}
	return false
}

func attr(e Element, ns, name string) (val string, found bool) {
	e.EachAttr(func(ans, an, av string) bool {
		if an == name && ans == ns {
			val, found = av, true
			return false
		}
		return true
	})
	return
}

func (s *Simple) matchAttr(e Element, ctx *Context) bool {
	name := s.Name
	html := ctx.HTML && e.Namespace() == htmlNS
	fold := s.Flag == 'i'
	if html && s.Flag == 0 && s.Op != AttrExists {
		fold = caseInsensitiveAttr[strings.ToLower(name)]
	}
	found := false
	e.EachAttr(func(ns, an, av string) bool {
		if s.Namespace != AnyNamespace && ns != s.Namespace {
			return true
		}
		if html {
			if !asciiEqualFold(an, name) {
				return true
			}
		} else if an != name {
			return true
		}
		if attrValueMatches(s.Op, av, s.Value, fold) {
			found = true
			return false
		}
		return true
	})
	return found
}

func attrValueMatches(op AttrOp, have, want string, fold bool) bool {
	if fold {
		have, want = asciiLower(have), asciiLower(want)
	}
	switch op {
	case AttrExists:
		return true
	case AttrEquals:
		return have == want
	case AttrIncludes:
		return want != "" && !strings.ContainsAny(want, " \t\n\f\r") && hasToken(have, want, false)
	case AttrDash:
		return have == want || strings.HasPrefix(have, want) && len(have) > len(want) && have[len(want)] == '-'
	case AttrPrefix:
		return want != "" && strings.HasPrefix(have, want)
	case AttrSuffix:
		return want != "" && strings.HasSuffix(have, want)
	case AttrContains:
		return want != "" && strings.Contains(have, want)
	}
	return false
}

// hasToken reports whether the whitespace-separated list contains tok.
func hasToken(list, tok string, fold bool) bool {
	for len(list) > 0 {
		i := strings.IndexAny(list, " \t\n\f\r")
		var w string
		if i < 0 {
			w, list = list, ""
		} else {
			w, list = list[:i], list[i+1:]
		}
		if w == tok || fold && asciiEqualFold(w, tok) {
			return true
		}
	}
	return false
}

// caseInsensitiveAttr lists the attributes whose values selectors
// compare ASCII case-insensitively on HTML elements (HTML Standard,
// "Case-sensitivity of selectors").
var caseInsensitiveAttr = map[string]bool{
	"accept": true, "accept-charset": true, "align": true, "alink": true, "axis": true,
	"bgcolor": true, "charset": true, "checked": true, "clear": true, "codetype": true,
	"color": true, "compact": true, "declare": true, "defer": true, "dir": true,
	"direction": true, "disabled": true, "enctype": true, "face": true, "frame": true,
	"hreflang": true, "http-equiv": true, "lang": true, "language": true, "link": true,
	"media": true, "method": true, "multiple": true, "nohref": true, "noresize": true,
	"noshade": true, "nowrap": true, "readonly": true, "rel": true, "rev": true,
	"rules": true, "scope": true, "scrolling": true, "selected": true, "shape": true,
	"target": true, "text": true, "type": true, "valign": true, "valuetype": true,
	"vlink": true,
}

func isScope(e Element, ctx *Context) bool {
	if ctx.Scope != nil {
		return e == ctx.Scope
	}
	return e.Parent() == nil
}

func (s *Simple) matchPseudo(e Element, ctx *Context) bool {
	switch s.Name {
	case "is", "where", "-webkit-any":
		return s.Args.matchNested(e, ctx)
	case "not":
		return !s.Args.matchNested(e, ctx)
	case "has":
		return s.matchHas(e, ctx)
	case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
		return s.matchNth(e, ctx)
	case "first-child":
		return e.PrevSibling() == nil
	case "last-child":
		return e.NextSibling() == nil
	case "only-child":
		return e.PrevSibling() == nil && e.NextSibling() == nil
	case "first-of-type", "last-of-type", "only-of-type":
		first, last := true, true
		if s.Name != "last-of-type" {
			first = countType(e, Element.PrevSibling) == 0
		}
		if s.Name != "first-of-type" {
			last = countType(e, Element.NextSibling) == 0
		}
		return first && last
	}
	if ctx.PseudoClass != nil {
		if m, ok := ctx.PseudoClass(e, s); ok {
			return m
		}
	}
	if sm, ok := e.(StateMatcher); ok {
		if m, ok := sm.MatchPseudoClass(s, ctx); ok {
			return m
		}
	}
	switch s.Name {
	case "root":
		return e.Parent() == nil
	case "scope":
		return isScope(e, ctx)
	case "empty":
		return e.IsEmpty()
	case "lang":
		return matchLang(e, s)
	case "dir":
		want := strings.ToLower(s.Raw[0].Value)
		return dirOf(e) == want
	case "defined":
		return true
	case "heading":
		level := headingLevel(e)
		if level == 0 || s.Raw == nil {
			return level > 0
		}
		for _, part := range css.SplitCommas(s.Raw) {
			if part = css.TrimWhitespace(part); len(part) == 1 && int(part[0].Num) == level {
				return true
			}
		}
		return false
	}
	return false
}

// headingLevel is the HTML computed heading level of an h1-h6 element
// (its number plus the headingoffset of it and its ancestors up to one
// with headingreset, at most 9), or 0 for other elements.
func headingLevel(e Element) int {
	name := e.LocalName()
	if e.Namespace() != htmlNS || len(name) != 2 || (name[0] != 'h' && name[0] != 'H') || name[1] < '1' || name[1] > '6' {
		return 0
	}
	level := int(name[1] - '0')
	for a := e; a != nil; a = a.Parent() {
		if a.Namespace() != htmlNS {
			continue
		}
		if v, ok := attr(a, "", "headingoffset"); ok {
			if n, ok := parseNonNegative(v); ok {
				level += n
			}
		}
		if _, ok := attr(a, "", "headingreset"); ok {
			break
		}
		if level > 9 {
			break
		}
	}
	return min(level, 9)
}

// parseNonNegative implements the HTML rules for parsing non-negative
// integers, capped to keep sums small.
func parseNonNegative(s string) (int, bool) {
	s = strings.TrimLeft(s, " \t\n\f\r")
	s = strings.TrimPrefix(s, "+")
	n, digits := 0, 0
	for digits < len(s) && s[digits] >= '0' && s[digits] <= '9' {
		if n < 1000 {
			n = n*10 + int(s[digits]-'0')
		}
		digits++
	}
	return n, digits > 0
}

func countType(e Element, next func(Element) Element) int {
	n := 0
	name, ns := e.LocalName(), e.Namespace()
	for s := next(e); s != nil; s = next(s) {
		if s.LocalName() == name && s.Namespace() == ns {
			n++
		}
	}
	return n
}

func (s *Simple) matchNth(e Element, ctx *Context) bool {
	if s.Args != nil && !s.Args.matchNested(e, ctx) {
		return false
	}
	next := Element.PrevSibling
	if s.Name == "nth-last-child" || s.Name == "nth-last-of-type" {
		next = Element.NextSibling
	}
	ofType := strings.HasSuffix(s.Name, "of-type")
	if !ofType && s.Args != nil && ctx.memo != nil {
		return nthMatches(int64(s.A), int64(s.B), int64(1+ctx.memo.count(s, e, next, ctx)))
	}
	idx := 1
	name, ns := e.LocalName(), e.Namespace()
	for x := next(e); x != nil; x = next(x) {
		switch {
		case ofType:
			if x.LocalName() == name && x.Namespace() == ns {
				idx++
			}
		case s.Args != nil:
			if s.Args.matchNested(x, ctx) {
				idx++
			}
		default:
			idx++
		}
	}
	return nthMatches(int64(s.A), int64(s.B), int64(idx))
}

// nthMatches reports whether idx = a*n + b for some integer n >= 0.
func nthMatches(a, b, idx int64) bool {
	if a == 0 {
		return idx == b
	}
	d := idx - b
	return d%a == 0 && d/a >= 0
}

// matchHas matches :has(relative selectors) with e as the anchor.
func (s *Simple) matchHas(e Element, ctx *Context) bool {
	for _, c := range s.Args {
		deep := false // does the selector reach below a sibling or child?
		for _, comb := range c.Combinators {
			if comb == Descendant || comb == Child {
				deep = true
			}
		}
		lead := c.Leading
		if lead == NoCombinator {
			lead = Descendant
		}
		try := func(x Element) bool {
			return c.match(len(c.Compounds)-1, x, ctx, e) == matched
		}
		found := false
		switch lead {
		case Descendant:
			walk(e, func(x Element) bool { found = try(x); return !found })
		case Child:
			for x := e.FirstChild(); x != nil && !found; x = x.NextSibling() {
				found = try(x) || deep && !walk(x, func(y Element) bool { return !try(y) })
			}
		case NextSibling, SubsequentSibling:
			for x := e.NextSibling(); x != nil && !found; x = x.NextSibling() {
				found = try(x) || deep && !walk(x, func(y Element) bool { return !try(y) })
				if lead == NextSibling && !hasSibling(c) {
					break
				}
			}
		}
		if found {
			return true
		}
	}
	return false
}

// hasSibling reports whether the relative selector has a sibling
// combinator after its leading one, so that subjects can lie beyond the
// anchor's next sibling.
func hasSibling(c *Complex) bool {
	for _, comb := range c.Combinators {
		if comb == NextSibling || comb == SubsequentSibling {
			return true
		}
	}
	return false
}

// matchLang implements :lang() with RFC 4647 extended filtering.
func matchLang(e Element, s *Simple) bool {
	lang, ok := langOf(e)
	if !ok {
		return false
	}
	for _, v := range s.Raw {
		if v.Type != css.Ident && v.Type != css.String {
			continue
		}
		if langMatches(lang, v.Value) {
			return true
		}
	}
	return false
}

// langOf finds the content language: the nearest xml:lang or (on HTML
// elements) lang attribute on the element or an ancestor.
func langOf(e Element) (string, bool) {
	for ; e != nil; e = e.Parent() {
		if v, ok := attr(e, xmlNS, "lang"); ok {
			return v, true
		}
		if e.Namespace() == htmlNS || e.Namespace() == svgNS {
			if v, ok := attr(e, "", "lang"); ok {
				return v, true
			}
		}
	}
	return "", false
}

const (
	xmlNS = "http://www.w3.org/XML/1998/namespace"
	svgNS = "http://www.w3.org/2000/svg"
)

// langMatches is RFC 4647 section 3.3.2 extended filtering of tag by
// rng, ASCII case-insensitive. An empty range matches an empty tag.
func langMatches(tag, rng string) bool {
	if rng == "" {
		return tag == ""
	}
	if tag == "" {
		return false
	}
	r := strings.Split(asciiLower(rng), "-")
	t := strings.Split(asciiLower(tag), "-")
	if r[0] != "*" && r[0] != t[0] {
		return false
	}
	ri, ti := 1, 1
	for ri < len(r) {
		switch {
		case r[ri] == "*":
			ri++
		case ti >= len(t):
			return false
		case r[ri] == t[ti]:
			ri++
			ti++
		case len(t[ti]) == 1:
			return false
		default:
			ti++
		}
	}
	return true
}

// dirOf returns "ltr" or "rtl" from the nearest dir attribute. dir=auto
// counts as ltr here; adapters with access to text implement it with
// [StateMatcher] (as [HTML] does).
func dirOf(e Element) string {
	for ; e != nil; e = e.Parent() {
		if e.Namespace() != htmlNS {
			continue
		}
		if v, ok := attr(e, "", "dir"); ok {
			switch asciiLower(v) {
			case "rtl":
				return "rtl"
			case "ltr", "auto":
				return "ltr"
			}
		}
	}
	return "ltr"
}

func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; 'A' <= c && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if c := b[j]; 'A' <= c && c <= 'Z' {
					b[j] = c + 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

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
