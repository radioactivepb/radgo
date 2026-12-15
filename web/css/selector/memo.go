package selector

import "sync"

// matchMemo caches results while one top-level match runs ([List.Match]
// or [Complex.Match] on one element), for selectors that nest selector
// lists (:is(), :where(), :not(), :has(), :nth-child(... of S), "&").
//
// Without it, a nested list is matched afresh at every element an outer
// combinator tries, so each level of nesting multiplies the cost: with
// descendant combinators by the tree depth (":is(:is(a b) c) d"). With
// it, every nested complex selector is matched at most once per
// (compound, element), and the descendant and subsequent-sibling steps
// reuse the answer for the element before, so one match costs
// O(selector size x (depth + siblings)) whatever the nesting.
//
// The memo is only valid while the tree and the context stay the same,
// which holds within one top-level match; it is dropped afterwards.
type matchMemo struct {
	ctx Context // the caller's context, with memo set
	res map[stepKey]bool
}

// stepKey names one memoized step of matching complex selector c.
type stepKey struct {
	c    *Complex
	i    int32 // compound index
	kind uint8 // stepMatch, stepAncestor or stepSibling
	e    Element
}

const (
	stepMatch    = iota // compound i and everything left of it match at e
	stepAncestor        // stepMatch holds at e or one of its ancestors
	stepSibling         // stepMatch holds at e or one of its earlier siblings
)

var memoPool = sync.Pool{New: func() any { return new(matchMemo) }}

func newMatchMemo(ctx *Context) *matchMemo {
	m := memoPool.Get().(*matchMemo)
	m.ctx = *ctx
	m.ctx.memo = m
	return m
}

// release returns m to the pool, dropping maps that grew large.
func (m *matchMemo) release() {
	if len(m.res) > 1<<12 {
		m.res = nil
	} else {
		clear(m.res)
	}
	m.ctx = Context{}
	memoPool.Put(m)
}

// nested reports whether the list has a selector that nests another
// list, so that matching it benefits from a matchMemo.
func (l List) nested() bool {
	for _, c := range l {
		if c.nested() {
			return true
		}
	}
	return false
}

func (c *Complex) nested() bool {
	for i := range c.Compounds {
		for j := range c.Compounds[i].Simples {
			if s := &c.Compounds[i].Simples[j]; s.Args != nil || s.Parent != nil {
				return true
			}
		}
	}
	return false
}

// matchNested matches a list nested in a simple selector (with no
// anchor, as matchAny does), memoized when a matchMemo is set.
func (l List) matchNested(e Element, ctx *Context) bool {
	if ctx.memo == nil {
		return l.matchAny(e, ctx)
	}
	for _, c := range l {
		if c.PseudoElement == "" && len(c.Compounds) > 0 && ctx.memo.match(c, len(c.Compounds)-1, e, ctx) {
			return true
		}
	}
	return false
}

// match reports whether compound i of c matches at e with everything
// left of it matching too (Complex.match with no anchor).
func (m *matchMemo) match(c *Complex, i int, e Element, ctx *Context) bool {
	k := stepKey{c, int32(i), stepMatch, e}
	if v, ok := m.res[k]; ok {
		return v
	}
	v := c.Compounds[i].match(e, ctx) && m.link(c, i, e, ctx)
	if m.res == nil {
		m.res = map[stepKey]bool{}
	}
	m.res[k] = v
	return v
}

// link checks the combinator to the left of compound i at e.
func (m *matchMemo) link(c *Complex, i int, e Element, ctx *Context) bool {
	if i == 0 {
		return true
	}
	switch c.Combinators[i-1] {
	case Descendant:
		return m.any(c, i-1, e.Parent(), Element.Parent, stepAncestor, ctx)
	case Child:
		p := e.Parent()
		return p != nil && m.match(c, i-1, p, ctx)
	case NextSibling:
		s := e.PrevSibling()
		return s != nil && m.match(c, i-1, s, ctx)
	case SubsequentSibling:
		return m.any(c, i-1, e.PrevSibling(), Element.PrevSibling, stepSibling, ctx)
	}
	return false
}

// any reports whether m.match(c, i, y) holds for x or any y reached from
// x by next. Each element's answer is stored, so later calls stop at the
// first element already known.
func (m *matchMemo) any(c *Complex, i int, x Element, next func(Element) Element, kind uint8, ctx *Context) bool {
	var path []Element
	res := false
	for ; x != nil; x = next(x) {
		if v, ok := m.res[stepKey{c, int32(i), kind, x}]; ok {
			res = v
			break
		}
		path = append(path, x)
		if m.match(c, i, x, ctx) {
			res = true
			break
		}
	}
	for _, y := range path {
		m.res[stepKey{c, int32(i), kind, y}] = res
	}
	return res
}
