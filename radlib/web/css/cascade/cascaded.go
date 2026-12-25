package cascade

import (
	"maps"

	"git.radon.win/radon/radgo/radlib/internal/cascaded"
	"git.radon.win/radon/radgo/radlib/web/css"
)

func init() {
	cascaded.Own = func(style any, name string) ([]css.Value, bool) {
		s := style.(*Style)
		p := s.c.reg.Lookup(name)
		if p == nil || p.IsShorthand() {
			return nil, false
		}
		v, inherited := s.specified(p)
		if inherited {
			return nil, false
		}
		if s.c.Compute != nil {
			v = s.Value(name)
		}
		return v, true
	}
	cascaded.Adopt = func(to, from any) {
		dst, src := to.(*Cascade), from.(*Cascade)
		dst.EnvVar = src.EnvVar
		props := src.index().props
		if len(props) == 0 {
			return
		}
		dst.mu.Lock()
		defer dst.mu.Unlock()
		if dst.registered == nil {
			dst.registered = map[string]*Registration{}
		}
		maps.Copy(dst.registered, props)
		dst.idx = nil
	}
}
