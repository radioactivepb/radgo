package cascade

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/property"
)

// maxSubstituted bounds the size of a value after var() substitution,
// in component values (counting those nested in functions and blocks),
// so that custom properties that reference each other repeatedly cannot
// grow values exponentially.
const maxSubstituted = 1 << 16

// maxCopied bounds the component values (nested ones included) that
// var() references copy in all of one element's declarations together. maxSubstituted alone
// limits one value, so a stylesheet of a few thousand declarations that
// each repeat a long custom property would otherwise make gigabytes.
const maxCopied = 1 << 15

// Custom returns the computed value of a custom property, and false
// when it has the guaranteed-invalid value (it is not set, or its
// value failed substitution or its registered syntax).
func (s *Style) Custom(name string) ([]css.Value, bool) {
	v, ok := s.custom[name]
	return v, ok
}

// CustomNames returns the custom properties that have a value on the
// element, inherited ones included, sorted.
func (s *Style) CustomNames() []string {
	out := make([]string, 0, len(s.custom))
	for n := range s.custom {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// customState tracks custom property resolution.
type customState struct {
	s     *Style
	state map[string]uint8 // 1 resolving, 2 done
	stack []string
	cycle map[string]bool
}

// computeCustom computes every custom property of the element: the
// inherited ones, the declared ones with var() substituted (properties
// in a reference cycle become guaranteed-invalid), and the initial
// values of registered ones.
func (s *Style) computeCustom() {
	s.custom = map[string][]css.Value{}
	st := &customState{s: s, state: map[string]uint8{}, cycle: map[string]bool{}}
	var names []string
	if s.parent != nil {
		for n := range s.parent.custom {
			names = append(names, n)
		}
	}
	for n := range s.win {
		if strings.HasPrefix(n, "--") {
			names = append(names, n)
		}
	}
	for n, r := range s.idx.props {
		if r.Initial != nil {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	s.resolving = st
	for _, n := range names {
		st.resolve(n)
	}
	s.resolving = nil
}

// resolve computes one custom property and reports whether it is
// valid.
func (st *customState) resolve(name string) bool {
	switch st.state[name] {
	case 2:
		_, ok := st.s.custom[name]
		return ok
	case 1:
		// A cycle: every property from name to the top of the stack is
		// in it.
		for i := len(st.stack) - 1; i >= 0; i-- {
			st.cycle[st.stack[i]] = true
			if st.stack[i] == name {
				break
			}
		}
		return false
	}
	st.state[name] = 1
	st.stack = append(st.stack, name)
	v, ok := st.value(name)
	st.stack = st.stack[:len(st.stack)-1]
	st.state[name] = 2
	if st.cycle[name] {
		v, ok = st.invalid(name)
	}
	if ok {
		st.s.custom[name] = v
	}
	return ok
}

// value computes a custom property's value.
func (st *customState) value(name string) ([]css.Value, bool) {
	s := st.s
	reg := s.idx.props[name]
	cd := s.win[name]
	if cd == nil {
		return st.unset(name, reg)
	}
	v := trim(cd.d.value)
	if kw, ok := property.IsWideKeyword(v); ok && !cd.d.sub {
		return st.keyword(name, reg, kw)
	}
	if cd.d.sub {
		var ok bool
		v, ok = s.substituteWith(v, func(ref string) ([]css.Value, bool) {
			if !st.resolve(ref) {
				return nil, false
			}
			return s.custom[ref], true
		})
		if !ok {
			return st.invalid(name)
		}
		v = trim(v)
		if reg != nil && reg.syntax != nil {
			if kw, ok := property.IsWideKeyword(v); ok {
				return st.keyword(name, reg, kw)
			}
		}
	}
	if reg != nil && reg.syntax != nil {
		if !s.c.reg.Match(reg.syntax, v) {
			return st.invalid(name)
		}
		if s.c.Compute != nil {
			v = s.c.Compute(s, name, v)
		}
	}
	return v, true
}

// keyword applies a CSS-wide keyword to a custom property.
func (st *customState) keyword(name string, reg *Registration, kw string) ([]css.Value, bool) {
	switch kw {
	case "initial":
		return st.initial(name, reg)
	case "inherit":
		return st.inherited(name, reg)
	}
	return st.unset(name, reg)
}

// unset is the value of a custom property with no cascaded value.
func (st *customState) unset(name string, reg *Registration) ([]css.Value, bool) {
	if reg != nil && !reg.Inherits {
		return st.initial(name, reg)
	}
	return st.inherited(name, reg)
}

// inherited takes the parent's value.
func (st *customState) inherited(name string, reg *Registration) ([]css.Value, bool) {
	if p := st.s.parent; p != nil {
		if v, ok := p.custom[name]; ok {
			return v, true
		}
		if reg == nil || reg.syntax == nil {
			return nil, false
		}
	}
	return st.initial(name, reg)
}

// initial is a custom property's computed initial value.
func (st *customState) initial(name string, reg *Registration) ([]css.Value, bool) {
	v, ok := initialCustom(reg)
	if ok && reg.syntax != nil && st.s.c.Compute != nil {
		v = st.s.c.Compute(st.s, name, v)
	}
	return v, ok
}

// invalid is the value of a custom property that is invalid at
// computed-value time: guaranteed-invalid when unregistered, else as if
// unset.
func (st *customState) invalid(name string) ([]css.Value, bool) {
	reg := st.s.idx.props[name]
	if reg == nil || reg.syntax == nil {
		return nil, false
	}
	return st.unset(name, reg)
}

// initialCustom is a custom property's initial value.
func initialCustom(reg *Registration) ([]css.Value, bool) {
	if reg == nil || reg.syntax == nil && reg.Initial == nil {
		return nil, false
	}
	return reg.Initial, true
}

// substitute replaces var() and env() in a value using the element's
// computed custom properties.
func (s *Style) substitute(vs []css.Value) ([]css.Value, bool) {
	return s.substituteWith(vs, func(name string) ([]css.Value, bool) {
		// Compute can ask for the font size, say, while the custom
		// properties are still being computed.
		if s.resolving != nil && !s.resolving.resolve(name) {
			return nil, false
		}
		v, ok := s.custom[name]
		return v, ok
	})
}

// substMemo shares var() substitution results between elements. A
// declaration substituted with the same custom property values (the very
// same slices, as inherited values are) always gives the same result, so
// a stylesheet that repeats a rule on every element makes one copy, not
// one per element.
type substMemo struct {
	mu sync.Mutex
	m  map[substKey]substResult
	n  int // component values held
}

type substKey struct {
	first *css.Value
	n     int
	sig   string
}

type substResult struct {
	v  []css.Value
	ok bool
	// refs keeps the custom property values whose addresses are in the
	// key's sig alive, so no new value can reuse an address while the
	// entry exists and be handed this result.
	refs []*css.Value
}

// maxMemoValues bounds what the memo holds before it starts over.
const maxMemoValues = 1 << 20

// memoRefs appends the names var() reads whatever the lookups return
// (those outside fallbacks) and reports false for values whose result
// also depends on anything else: env(), or a fallback that has var().
func memoRefs(vs []css.Value, names []string) ([]string, bool) {
	for _, v := range vs {
		switch {
		case v.IsFunction("env"):
			return nil, false
		case v.IsFunction("var"):
			name, fallback, _, ok := splitVar(v)
			if !ok || hasSubstitution(fallback) {
				return nil, false
			}
			names = append(names, name)
		case len(v.Children) > 0:
			var ok bool
			if names, ok = memoRefs(v.Children, names); !ok {
				return nil, false
			}
		}
	}
	return names, true
}

// substituteWith replaces var() and env(), looking custom properties up
// with lookup.
func (s *Style) substituteWith(vs []css.Value, lookup func(string) ([]css.Value, bool)) ([]css.Value, bool) {
	var key substKey
	var refs []*css.Value
	memo := s.idx != nil && len(vs) > 0
	if memo {
		var names []string
		if names, memo = memoRefs(vs, nil); memo {
			var sig []byte
			for _, name := range names {
				val, found := lookup(name)
				var p *css.Value
				if len(val) > 0 {
					p = &val[0]
					refs = append(refs, p)
				}
				sig = fmt.Appendf(sig, "%p/%d/%t;", p, len(val), found)
			}
			key = substKey{&vs[0], len(vs), string(sig)}
			m := &s.idx.memo
			m.mu.Lock()
			r, hit := m.m[key]
			m.mu.Unlock()
			if hit {
				return r.v, r.ok
			}
		}
	}
	n := 0
	out, ok := s.subst(vs, lookup, &n)
	if memo {
		m := &s.idx.memo
		m.mu.Lock()
		if m.m == nil || m.n > maxMemoValues {
			m.m, m.n = map[substKey]substResult{}, 0
		}
		m.m[key] = substResult{out, ok, refs}
		m.n += len(out) + 1
		m.mu.Unlock()
	}
	return out, ok
}

func (s *Style) subst(vs []css.Value, lookup func(string) ([]css.Value, bool), n *int) ([]css.Value, bool) {
	out := make([]css.Value, 0, len(vs))
	for _, v := range vs {
		switch {
		case v.IsFunction("var") || v.IsFunction("env"):
			name, fallback, hasFallback, ok := splitVar(v)
			if !ok {
				return nil, false
			}
			var val []css.Value
			found := false
			if v.IsFunction("var") {
				val, found = lookup(name)
			} else {
				val, found = s.envVar(name)
			}
			if !found {
				if !hasFallback {
					return nil, false
				}
				val, ok = s.subst(fallback, lookup, n)
				if !ok {
					return nil, false
				}
			}
			// Count every node of val, not just its top level: a
			// reference nested in a function would otherwise double a
			// shared tree at each level while adding only 1 here.
			size := countValues(val, maxSubstituted)
			*n += size
			if found {
				s.copied += size
			}
			if *n > maxSubstituted || found && s.copied > maxCopied {
				return nil, false
			}
			out = append(out, val...)
		case len(v.Children) > 0 && hasSubstitution(v.Children):
			*n++
			ch, ok := s.subst(v.Children, lookup, n)
			if !ok {
				return nil, false
			}
			v.Children = ch
			out = append(out, v)
		default:
			*n += countValues([]css.Value{v}, maxSubstituted)
			if *n > maxSubstituted {
				return nil, false
			}
			out = append(out, v)
		}
	}
	return out, true
}

// countValues returns the number of component values in vs, nested ones
// included, stopping once it passes limit (so it returns at most
// limit+1 and costs O(limit) even for a huge shared tree).
func countValues(vs []css.Value, limit int) int {
	n := 0
	var walk func([]css.Value)
	walk = func(vs []css.Value) {
		for i := range vs {
			if n > limit {
				return
			}
			n++
			if len(vs[i].Children) > 0 {
				walk(vs[i].Children)
			}
		}
	}
	walk(vs)
	return n
}

// splitVar splits var(--name, fallback) or env(name, fallback).
func splitVar(v css.Value) (name string, fallback []css.Value, hasFallback, ok bool) {
	args := v.Children
	i := 0
	for i < len(args) && args[i].Type != css.Comma {
		i++
	}
	head := trim(args[:i])
	if len(head) != 1 || head[0].Type != css.Ident {
		return "", nil, false, false
	}
	name = head[0].Value
	if v.IsFunction("var") && !strings.HasPrefix(name, "--") {
		return "", nil, false, false
	}
	if i < len(args) {
		return name, trim(args[i+1:]), true, true
	}
	return name, nil, false, true
}

// envVar looks up an env() variable.
func (s *Style) envVar(name string) ([]css.Value, bool) {
	if s.c.EnvVar != nil {
		if v, ok := s.c.EnvVar(name); ok {
			return v, true
		}
	}
	if strings.HasPrefix(name, "safe-area-") || strings.HasPrefix(name, "keyboard-inset-") {
		return []css.Value{{Token: css.Token{Type: css.Dimension, Num: 0, Repr: "0", Integer: true, Unit: "px"}}}, true
	}
	return nil, false
}

// hasSubstitution reports whether a value uses var() or env().
func hasSubstitution(vs []css.Value) bool {
	for _, v := range vs {
		if v.IsFunction("var") || v.IsFunction("env") {
			return true
		}
		if len(v.Children) > 0 && hasSubstitution(v.Children) {
			return true
		}
	}
	return false
}
