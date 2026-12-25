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
		// What Value has computed counts for the limit, and not what is asked
		// for here again and again, for each SVG of a page.
		copied := s.copied
		v, inherited := s.specified(p)
		s.copied = copied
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
		own := dst.index().props // an @property rule there comes later than src's
		src.mu.Lock()
		registered := maps.Clone(src.registered)
		src.mu.Unlock()
		dst.mu.Lock()
		defer dst.mu.Unlock()
		if dst.registered == nil {
			dst.registered = map[string]*Registration{}
		}
		for name, r := range props {
			if registered[name] != nil || own[name] == nil {
				dst.registered[name] = r
			}
		}
		dst.idx = nil
	}
}
