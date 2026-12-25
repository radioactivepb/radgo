package render

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// defaultWeight is the lineweight that CAD programs give a line that has
// none, in 1/100 mm.
const defaultWeight = 25

// linetype is a pattern in drawing units: dashes, and gaps as negative
// numbers. Nil is a solid line.
type linetype []float64

// layer is what a layer gives its entities.
type layer struct {
	hidden bool
	color  gfx.Color
	weight int // in 1/100 mm
	lt     linetype
}

// look is how one entity is drawn.
type look struct {
	color  gfx.Color
	weight int // in 1/100 mm
	lt     linetype
}

// styles resolves the looks of entities.
type styles struct {
	o      *Options
	fore   gfx.Color // of index 7
	table  map[string]*drawing.Layer
	types  map[string]linetype
	fonts  map[string]*drawing.TextStyle
	layers map[string]*layer // by the name as the entities have it
	// The last answer, as neighbours are mostly on one layer.
	lastName string
	last     *layer
	keys     map[string]string // see key
}

// key is how names compare: without regard to case.
func key(name string) string { return strings.ToUpper(name) }

// key is key for the name that an entity has. It keeps those of long names,
// which many entities of a small file can share.
func (s *styles) key(name string) string {
	if len(name) <= 64 {
		return key(name)
	}
	k, ok := s.keys[name]
	if !ok {
		if s.keys == nil {
			s.keys = map[string]string{}
		}
		k = key(name)
		s.keys[name] = k
	}
	return k
}

func newStyles(d *drawing.Drawing, o *Options) *styles {
	s := &styles{
		o: o, fore: gfx.RGB(0, 0, 0),
		table: map[string]*drawing.Layer{}, types: map[string]linetype{},
		fonts: map[string]*drawing.TextStyle{}, layers: map[string]*layer{},
	}
	if b := o.Background; 299*int(b.R)+587*int(b.G)+114*int(b.B) < 128*1000 {
		s.fore = gfx.RGB(255, 255, 255)
	}
	// The first of names that differ in case only counts, as in the files.
	for i := range d.Layers {
		if k := key(d.Layers[i].Name); s.table[k] == nil {
			s.table[k] = &d.Layers[i]
		}
	}
	for i := range d.Linetypes {
		k := key(d.Linetypes[i].Name)
		if _, ok := s.types[k]; !ok {
			s.types[k] = pattern(d.Linetypes[i].Pattern, o.LinetypeScale)
		}
	}
	for _, k := range []string{"", "BYLAYER", "BYBLOCK", "CONTINUOUS"} {
		delete(s.types, k)
	}
	for i := range d.TextStyles {
		if k := key(d.TextStyles[i].Name); s.fonts[k] == nil {
			s.fonts[k] = &d.TextStyles[i]
		}
	}
	return s
}

// pattern returns the usable form of a linetype's pattern.
func pattern(p []float64, scale float64) linetype {
	p = p[:min(len(p), 12)] // as many as the files have
	lt := make(linetype, len(p))
	gap := false
	for i, v := range p {
		lt[i] = v * scale
		if bad(lt[i]) {
			return nil
		}
		gap = gap || lt[i] < 0
	}
	if !gap {
		return nil
	}
	return lt
}

// color returns the colour of index aci, or of c where that is zero.
func (s *styles) color(aci int, c drawing.Color, trueColor bool) gfx.Color {
	switch {
	case s.o.Mono:
		return s.fore
	case trueColor:
	case aci == 7, aci == drawing.ACIByBlock:
		return s.fore
	case aci >= 1 && aci <= 255:
		c = drawing.ACIColor(aci)
	case drawing.NearestACI(c) == 7:
		return s.fore
	}
	return gfx.RGB(c.R, c.G, c.B)
}

// weight returns a lineweight as a file would keep it.
func weight(w int, hairline bool) int {
	switch {
	case w > 0:
		return drawing.NearestLineweight(float64(w) / 100)
	case w == 0 && hairline:
		return 0
	}
	return defaultWeight
}

// layer returns the layer called name.
func (s *styles) layer(name string) *layer {
	if s.last != nil && name == s.lastName {
		return s.last
	}
	l := s.layers[name]
	if l == nil {
		k := key(name)
		if k == "" {
			k = "0"
		}
		if l = s.layers[k]; l == nil {
			l = s.resolve(name, k)
			s.layers[k] = l
		}
		s.layers[name] = l
	}
	s.lastName, s.last = name, l
	return l
}

// resolve looks a layer up. k is the key of its name.
func (s *styles) resolve(name, k string) *layer {
	if name == "" {
		name = "0"
	}
	from := drawing.Layer{Name: name, ACI: 7}
	if t := s.table[k]; t != nil {
		from = *t
	}
	l := &layer{
		color:  s.color(max(from.ACI, 0), from.Color, from.TrueColor),
		weight: weight(from.Lineweight, from.Hairline),
		lt:     s.types[key(from.Linetype)],
	}
	from.NoPlot = from.NoPlot || k == "DEFPOINTS"
	if s.o.Show != nil {
		l.hidden = !s.o.Show(from)
	} else {
		l.hidden = from.Off || from.Frozen || s.o.Plot && from.NoPlot
	}
	return l
}

// look returns how an entity of style st is drawn, and false if it isn't.
func (s *styles) look(st *drawing.Style) (look, bool) {
	l := s.layer(st.Layer)
	if l.hidden {
		return look{}, false
	}
	k := look{l.color, l.weight, l.lt}
	if st.ACI != drawing.ACIByLayer {
		// The index 7 wins over a true colour.
		seven := st.ACI == 7 || (st.ACI < drawing.ACIByBlock || st.ACI == 0 || st.ACI > drawing.ACIByLayer) && drawing.NearestACI(st.Color) == 7
		k.color = s.color(st.ACI, st.Color, st.TrueColor && !seven)
	} else if st.TrueColor {
		k.color = s.color(1, st.Color, true)
	}
	if st.Lineweight != drawing.LineweightByLayer {
		k.weight = weight(st.Lineweight, st.Hairline)
	}
	switch t := st.Linetype; {
	case t == "" || strings.EqualFold(t, "ByLayer"):
	case strings.EqualFold(t, "Continuous") || strings.EqualFold(t, "ByBlock"):
		k.lt = nil
	default:
		if lt, ok := s.types[s.key(t)]; ok {
			k.lt = lt
		}
	}
	return k, true
}

// textStyle returns the entry for name, or Standard for a name that isn't
// listed, as drawing.Text says.
func (s *styles) textStyle(name string) *drawing.TextStyle {
	if ts := s.fonts[s.key(name)]; ts != nil && name != "" {
		return ts
	}
	if ts := s.fonts["STANDARD"]; ts != nil {
		return ts
	}
	return arialStyle
}

// arialStyle is the style of text in a drawing without a Standard style.
var arialStyle = &drawing.TextStyle{FontFile: "arial.ttf"}

// dashes is a linetype fitted to a line of a given length, in canvas units.
type dashes struct {
	els     []float64 // of one repeat
	period  float64
	start   float64 // where the first repeat starts; can be negative
	repeats float64 // whole ones; a last, partial one follows unless closed
	length  float64
	ends    bool // the line begins and ends in a dash
	closed  bool
}

// slack is the part of a repeat that a length may be off by rounding. Lines are
// often a whole number of repeats long, and their dashes would jump in a
// view that is moved.
const slack = 1e-6

// fitDashes lays the pattern along a line of this length as AutoCAD does:
// the repeats in the middle, and what is left over divided between a longer
// first and last dash. Around a closed curve it takes a whole number of
// repeats. It returns false for a line that is solid: one too short for the
// pattern, one so long that rounding would move the dashes, or a pattern
// shorter than smallest.
func fitDashes(d *dashes, lt linetype, scale, length, smallest float64, closed bool) bool {
	d.els = d.els[:0]
	d.period = 0
	for _, v := range lt {
		d.els = append(d.els, v*scale)
		d.period += math.Abs(v) * scale
	}
	if len(lt) == 0 || !(d.period >= smallest) || !(length >= d.period*(1-slack)) || !(length <= 1e12*d.period) {
		return false
	}
	d.length, d.closed = length, closed
	n := math.Floor(length/d.period + slack)
	if closed {
		n = math.Floor(length/d.period + 0.5 + slack)
		k := length / n / d.period
		for i := range d.els {
			d.els[i] *= k
		}
		d.period *= k
		d.start = 0
	} else {
		d.start = (length - n*d.period) / 2
		if d.els[0] > 0 {
			d.start -= d.els[0] / 2
		}
	}
	d.ends = !closed && d.els[0] > 0
	d.repeats = n
	return true
}

// each calls f for every dash that meets [a, b], until f returns false. A
// dot has from equal to to.
func (d *dashes) each(a, b float64, f func(from, to float64) bool) {
	for k := max(0, math.Floor((a-d.start)/d.period)-1); k <= d.repeats; k++ {
		if d.closed && k == d.repeats {
			return
		}
		s := d.start + k*d.period
		if s > b {
			return
		}
		for i, v := range d.els {
			from, to := s, s+max(v, 0)
			s += math.Abs(v)
			if v < 0 {
				continue
			}
			if i == 0 && d.ends {
				if k == 0 {
					from = 0
				}
				if k == d.repeats {
					to = d.length
				}
			}
			if to >= a && from <= b && from <= d.length && !f(max(from, 0), min(to, d.length)) {
				return
			}
			if k == d.repeats && d.ends {
				break // the last repeat is a dash only
			}
		}
	}
}
