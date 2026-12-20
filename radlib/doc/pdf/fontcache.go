package pdf

// cachedFont loads a font resource once per Reader.
func (r *Reader) cachedFont(o Object, ps *pass) *font {
	ref, isRef := o.(Ref)
	if isRef {
		r.mu.Lock()
		if r.fonts == nil {
			r.fonts = map[Ref]*font{}
		}
		f, ok := r.fonts[ref]
		r.mu.Unlock()
		if ok {
			return f
		}
	}
	f := r.loadFont(o, ps)
	if isRef {
		r.mu.Lock()
		if len(r.fonts) > 4096 {
			clear(r.fonts)
		}
		r.fonts[ref] = f
		r.mu.Unlock()
	}
	return f
}
