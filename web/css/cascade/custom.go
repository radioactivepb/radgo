package cascade

import (
	"sort"
	"strings"

	"git.radon.win/radon/radlib-go/web/css"
	"git.radon.win/radon/radlib-go/web/css/property"
)

// maxSubstituted bounds the size of a value after var() substitution,
// in component values, so that custom properties that reference each
// other repeatedly cannot grow values exponentially.
const maxSubstituted = 1 << 16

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
	for _, n := range names {
		st.resolve(n)
	}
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
		v, ok := s.custom[name]
		return v, ok
	})
}

// substituteWith replaces var() and env(), looking custom properties up
// with lookup.
func (s *Style) substituteWith(vs []css.Value, lookup func(string) ([]css.Value, bool)) ([]css.Value, bool) {
	n := 0
	out, ok := s.subst(vs, lookup, &n)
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
			*n += len(val)
			if *n > maxSubstituted {
				return nil, false
			}
			out = append(out, val...)
		case len(v.Children) > 0 && hasSubstitution(v.Children):
			ch, ok := s.subst(v.Children, lookup, n)
			if !ok {
				return nil, false
			}
			v.Children = ch
			out = append(out, v)
		default:
			*n++
			if *n > maxSubstituted {
				return nil, false
			}
			out = append(out, v)
		}
	}
	return out, true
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
