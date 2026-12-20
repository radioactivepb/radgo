package pdf

// Annotation flags.
const (
	annotInvisible = 1 << 0
	annotHidden    = 1 << 1
	annotPrint     = 1 << 2
	annotNoView    = 1 << 5
)

// appearance returns the normal appearance stream of an annotation, or
// nil.
func (r *Reader) appearance(a Dict) *Stream {
	ap, ok := r.Resolve(a["AP"]).(Dict)
	if !ok {
		return nil
	}
	switch n := r.Resolve(ap["N"]).(type) {
	case *Stream:
		return n
	case Dict:
		state, _ := r.Resolve(a["AS"]).(Name)
		if s, ok := r.Resolve(n[state]).(*Stream); ok {
			return s
		}
		if state == "" && len(n) == 1 {
			for _, v := range n {
				s, _ := r.Resolve(v).(*Stream)
				return s
			}
		}
	}
	return nil
}

// annotations draws the page's annotation appearances, as viewers show
// them on screen (forPrint selects the printing rules instead).
func (in *interp) annotations(p *Page, forPrint bool) {
	r := in.r
	annots, _ := r.Resolve(p.Dict["Annots"]).(Array)
	for i, o := range annots {
		if i > 1<<16 {
			break
		}
		a, ok := r.Resolve(o).(Dict)
		if !ok {
			continue
		}
		st, _ := r.Resolve(a["Subtype"]).(Name)
		if st == "Popup" {
			continue
		}
		flags, _ := Int(r.Resolve(a["F"]))
		if flags&annotHidden != 0 || (!forPrint && flags&annotNoView != 0) || (forPrint && flags&annotPrint == 0) {
			continue
		}
		s := r.appearance(a)
		if s == nil {
			continue
		}
		rect, ok := r.RectOf(a["Rect"])
		if !ok {
			continue
		}
		bbox, ok := r.RectOf(s.Dict["BBox"])
		if !ok {
			continue
		}
		m, _ := matrixOf(r.Resolve(s.Dict["Matrix"]))
		// Transform the bbox by Matrix and fit the result to Rect.
		xs, ys := [4]float64{}, [4]float64{}
		for k, pt := range [4][2]float64{{bbox.X0, bbox.Y0}, {bbox.X1, bbox.Y0}, {bbox.X1, bbox.Y1}, {bbox.X0, bbox.Y1}} {
			xs[k], ys[k] = m.Apply(pt[0], pt[1])
		}
		tb := Rect{min(xs[0], xs[1], xs[2], xs[3]), min(ys[0], ys[1], ys[2], ys[3]), max(xs[0], xs[1], xs[2], xs[3]), max(ys[0], ys[1], ys[2], ys[3])}
		if tb.Dx() <= 0 || tb.Dy() <= 0 {
			continue
		}
		sx, sy := rect.Dx()/tb.Dx(), rect.Dy()/tb.Dy()
		fit := Matrix{sx, 0, 0, sy, rect.X0 - tb.X0*sx, rect.Y0 - tb.Y0*sy}
		saved := in.gs.ctm
		in.save()
		in.gs.ctm = fit.Mul(saved)
		ref, _ := o.(Ref)
		_ = ref
		in.form(s, p.Resources)
		in.restore()
	}
}
