package pdf

import (
	"errors"
	"math"
	"reflect"
	"unicode/utf8"
)

// pathOp is a path segment in device space.
type pathOp uint8

const (
	pathMove pathOp = iota
	pathLine
	pathCubic
	pathClose
)

type pathSeg struct {
	op  pathOp
	pts [3][2]float64
}

type path struct {
	segs     []pathSeg
	cur      [2]float64 // user space current point
	start    [2]float64
	hasPoint bool
}

func (p *path) reset() {
	p.segs = p.segs[:0]
	p.hasPoint = false
}

// colorState is a color space and the current color in it.
type colorState struct {
	space   Object // resolved color space (Name or Array)
	comps   []float64
	pattern Name // the pattern name for /Pattern spaces
}

// gstate is the graphics state.
type gstate struct {
	ctm         Matrix
	fill        colorState
	stroke      colorState
	lineWidth   float64
	lineCap     int
	lineJoin    int
	miterLimit  float64
	dash        []float64
	dashPhase   float64
	fillAlpha   float64
	strokeAlpha float64
	blend       Name
	softMask    Object // nil or the /SMask dictionary
	overprint   bool
	flatness    float64

	// Text state.
	font      *font
	fontSize  float64
	charSpace float64
	wordSpace float64
	hScale    float64 // 1 = 100%
	leading   float64
	render    int
	rise      float64
	knockout  bool
}

func newGState(ctm Matrix) gstate {
	return gstate{
		ctm:         ctm,
		fill:        colorState{space: Name("DeviceGray"), comps: []float64{0}},
		stroke:      colorState{space: Name("DeviceGray"), comps: []float64{0}},
		lineWidth:   1,
		miterLimit:  10,
		fillAlpha:   1,
		strokeAlpha: 1,
		blend:       "Normal",
		hScale:      1,
	}
}

// glyphInfo describes one shown character.
type glyphInfo struct {
	font    *font
	code    charCode
	text    string
	trm     Matrix  // glyph space (1/1000 unless Type3) to device space
	tsm     Matrix  // text space (scaled by the font size) to device space
	advance float64 // advance in text space units, before Tc/Tw
	space   bool    // code 32 in a single-byte encoding (word spacing applied)
	actual  bool    // text replaced by /ActualText
}

// device receives what the interpreter draws. Implementations ignore what
// they do not need.
type device interface {
	fillPath(p *path, evenOdd bool, gs *gstate)
	strokePath(p *path, gs *gstate)
	clipPath(p *path, evenOdd bool, gs *gstate)
	glyph(gs *gstate, g *glyphInfo)
	image(gs *gstate, img *Stream, res Dict)
	shade(gs *gstate, sh Object, res Dict)
	save()
	restore()
	beginGroup(gs *gstate, form *Stream, bbox Rect, res Dict) bool
	endGroup(gs *gstate)
	// type3 reports whether Type 3 glyph procedures should be run.
	type3() bool
}

// Limits of the interpreter. Content left out for one of them is reported
// with an error wrapping ErrTooLarge (see interp.fail).
const (
	// maxContentOps bounds the operators run for one page, counting
	// those of its forms and glyph procedures each time they are drawn.
	maxContentOps = 50_000_000
	// maxRunDepth bounds nested content streams: the page's own, then
	// each form XObject or Type 3 glyph procedure drawn from it.
	maxRunDepth = 32
	// maxType3Depth bounds the nesting a Type 3 glyph procedure is run
	// from: a glyph shown deeper than this is not drawn.
	maxType3Depth = 8
)

// limitError reports content left out for one of the limits above. It
// wraps ErrTooLarge, so callers test for every limit with errors.Is.
type limitError string

func (e limitError) Error() string { return "pdf: " + string(e) }
func (limitError) Unwrap() error   { return ErrTooLarge }

const (
	errContentOps limitError = "content operator limit reached (50,000,000 a page)"
	errRunDepth   limitError = "forms or glyph procedures nested too deep (32 levels)"
	errType3Depth limitError = "Type 3 glyph shown too deep to draw (8 levels)"
)

type interp struct {
	r           *Reader
	dev         device
	gs          gstate
	stack       []gstate
	path        path
	clipPending int // 0 none, 1 nonzero, 2 even-odd
	tm, tlm     Matrix
	inText      bool
	fonts       map[Object]*font
	direct      map[uintptr]directFont // direct font dictionaries loaded
	extGS       map[uintptr]extGState  // ExtGState dictionaries parsed
	props       map[uintptr]propsText  // named property lists' /ActualText decoded
	depth       int
	forms       map[Ref]bool // forms and glyph procedures being drawn
	ops         int
	maxOps      int
	decoded     int64        // bytes of form and glyph streams decoded so far
	err         error        // first form or glyph stream skipped for a limit
	ps          *pass        // the page read decodes are charged to; nil for none
	actual      []actualText // open marked-content spans, at most maxMarkedDepth
	actualOver  int          // spans opened past maxMarkedDepth and not yet closed
	actualTop   int          // 1 + index in actual of the innermost span with text; 0 for none
	codes       []charCode
}

// directFont is a font loaded from a direct font dictionary, d.
type directFont struct {
	d Dict
	f *font
}

type actualText struct {
	text    string
	emitted bool
	active  bool
	prevTop int // interp.actualTop when the span was opened
}

const (
	// maxMarkedDepth bounds the marked-content stack, like the gstate
	// stack (#405). Spans opened deeper are counted, not kept, so their
	// EMC still pairs; their /ActualText is ignored.
	maxMarkedDepth = 1024
	// maxActualText bounds the bytes of text one /ActualText span gives
	// (#404): about a page of prose, far more than real replacement text,
	// and only about 2*maxActualText bytes of the string are read.
	maxActualText = 4096
	// maxDash bounds a dash array (d operator, ExtGState /D; #408).
	maxDash = 64
	// maxDeviceN is the colorant limit of a DeviceN space (ISO 32000-2
	// Annex C; #408).
	maxDeviceN = 32
)

// actualTextString decodes an /ActualText string, reading at most a
// bounded prefix of it and giving at most maxActualText bytes.
func actualTextString(s String) string {
	// Room for a byte order mark and maxActualText UTF-16 units, or
	// maxActualText bytes of PDFDocEncoding or UTF-8.
	if lim := 3 + 2*maxActualText; len(s) > lim {
		s = s[:lim]
		if len(s) >= 2 && (s[0] == 0xfe && s[1] == 0xff || s[0] == 0xff && s[1] == 0xfe) {
			s = s[:len(s)-len(s)%2] // whole UTF-16 units after the 2-byte mark
			if n := len(s); n >= 4 {
				hi := s[n-2]
				if s[0] == 0xff {
					hi = s[n-1]
				}
				if hi&0xfc == 0xd8 {
					s = s[:n-2] // no lone high surrogate at the cut
				}
			}
		}
	}
	t := TextString(s)
	if len(t) > maxActualText {
		n := maxActualText
		for n > 0 && !utf8.RuneStart(t[n]) {
			n--
		}
		t = t[:n]
	}
	return t
}

func newInterp(r *Reader, dev device, ctm Matrix) *interp {
	return &interp{
		r:      r,
		dev:    dev,
		gs:     newGState(ctm),
		fonts:  map[Object]*font{},
		forms:  map[Ref]bool{},
		maxOps: maxContentOps,
	}
}

// stream decodes a form or glyph procedure stream, charging its size to
// the page. A page may invoke one stream any number of times, and each
// invocation decodes it again, so without a total a small file could have
// gigabytes decoded: once the page has decoded Options.MaxStreamSize bytes
// in all, further streams are skipped.
//
// A stream skipped for a limit (this page total, the stream's own
// MaxStreamSize, or the document's MaxDecodeTotal) is recorded in in.err,
// so the caller can report the page's content as incomplete, as
// Page.Contents does. A stream that fails for another reason (a corrupt
// filter, say) is skipped without an error, as a best-effort reader of a
// damaged file should.
func (in *interp) stream(s *Stream) ([]byte, bool) {
	limit := in.r.opt.MaxStreamSize
	if in.decoded > limit {
		in.fail(ErrTooLarge)
		return nil, false
	}
	data, err := in.r.readStream(s, in.ps)
	switch {
	case err == nil:
		in.decoded += int64(len(data)) + 1024
	case errors.Is(err, ErrTooLarge):
		in.decoded += limit // the whole limit was decoded to find that out
		in.fail(err)
	default:
		in.decoded += 64 << 10
	}
	return data, err == nil
}

// fail records err as the reason content was skipped. ErrDecodeBudget
// replaces an earlier ErrTooLarge, so a caller that stops on a spent
// document budget (Reader.Text) sees it.
func (in *interp) fail(err error) {
	if in.err == nil || errors.Is(err, ErrDecodeBudget) && !errors.Is(in.err, ErrDecodeBudget) {
		in.err = err
	}
}

func (in *interp) res(res Dict, cat, name Name) Object {
	d, ok := in.r.Resolve(res[cat]).(Dict)
	if !ok {
		return nil
	}
	return d[name]
}

// run interprets a content stream with the given resources.
func (in *interp) run(data []byte, res Dict) {
	if in.depth >= maxRunDepth {
		in.fail(errRunDepth)
		return
	}
	in.depth++
	defer func() { in.depth-- }()
	base := len(in.stack)
	parseContent(data, func(op Op) bool {
		in.ops++
		if in.ops > in.maxOps {
			in.fail(errContentOps)
			return false
		}
		in.do(op, res)
		return true
	})
	// Unbalanced q: restore to where this stream started.
	for len(in.stack) > base {
		in.restore()
	}
}

func (in *interp) save() {
	if len(in.stack) > 1024 {
		return
	}
	in.stack = append(in.stack, in.gs)
	in.dev.save()
}

func (in *interp) restore() {
	if len(in.stack) == 0 {
		return
	}
	in.gs = in.stack[len(in.stack)-1]
	in.stack = in.stack[:len(in.stack)-1]
	in.dev.restore()
}

func nums(args []Object, n int) ([]float64, bool) {
	if len(args) < n {
		return nil, false
	}
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		v, ok := Num(args[len(args)-n+i])
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, false
		}
		out[i] = v
	}
	return out, true
}

func (in *interp) point(x, y float64) [2]float64 {
	dx, dy := in.gs.ctm.Apply(x, y)
	return [2]float64{dx, dy}
}

// maxPathSegs bounds the segments of one path being built. Each operator
// adds a 56-byte segment, so without it a content stream of "0 0 m" lines
// held gigabytes before any painting operator ended the path.
const maxPathSegs = 1 << 21

func (in *interp) do(op Op, res Dict) {
	a := op.Args
	p := &in.path
	switch op.Name {
	case "m", "l", "c", "v", "y", "h", "re":
		if len(p.segs) >= maxPathSegs {
			return
		}
	}
	switch op.Name {
	// Graphics state.
	case "q":
		in.save()
	case "Q":
		in.restore()
	case "cm":
		if v, ok := nums(a, 6); ok {
			in.gs.ctm = Matrix{v[0], v[1], v[2], v[3], v[4], v[5]}.Mul(in.gs.ctm)
		}
	case "w":
		if v, ok := nums(a, 1); ok {
			in.gs.lineWidth = math.Abs(v[0])
		}
	case "J":
		if v, ok := nums(a, 1); ok {
			in.gs.lineCap = int(v[0])
		}
	case "j":
		if v, ok := nums(a, 1); ok {
			in.gs.lineJoin = int(v[0])
		}
	case "M":
		if v, ok := nums(a, 1); ok {
			in.gs.miterLimit = v[0]
		}
	case "d":
		if len(a) >= 2 {
			arr, _ := in.r.Resolve(a[0]).(Array)
			in.gs.dash = in.gs.dash[:0:0]
			for _, e := range arr {
				if len(in.gs.dash) == maxDash {
					break
				}
				if v, ok := Num(e); ok && v >= 0 {
					in.gs.dash = append(in.gs.dash, v)
				}
			}
			in.gs.dashPhase, _ = Num(a[1])
		}
	case "i":
		if v, ok := nums(a, 1); ok {
			in.gs.flatness = v[0]
		}
	case "ri":
	case "gs":
		if len(a) >= 1 {
			if n, ok := a[0].(Name); ok {
				in.extGState(in.r.Resolve(in.res(res, "ExtGState", n)), res)
			}
		}

	// Path construction.
	case "m":
		if v, ok := nums(a, 2); ok {
			p.cur = [2]float64{v[0], v[1]}
			p.start = p.cur
			p.hasPoint = true
			p.segs = append(p.segs, pathSeg{op: pathMove, pts: [3][2]float64{in.point(v[0], v[1])}})
		}
	case "l":
		if v, ok := nums(a, 2); ok {
			if !p.hasPoint {
				in.do(Op{"m", a}, res)
				return
			}
			p.cur = [2]float64{v[0], v[1]}
			p.segs = append(p.segs, pathSeg{op: pathLine, pts: [3][2]float64{in.point(v[0], v[1])}})
		}
	case "c", "v", "y":
		n := 6
		if op.Name != "c" {
			n = 4
		}
		v, ok := nums(a, n)
		if !ok || !p.hasPoint {
			return
		}
		var c1, c2, e [2]float64
		switch op.Name {
		case "c":
			c1, c2, e = [2]float64{v[0], v[1]}, [2]float64{v[2], v[3]}, [2]float64{v[4], v[5]}
		case "v":
			c1, c2, e = p.cur, [2]float64{v[0], v[1]}, [2]float64{v[2], v[3]}
		case "y":
			c1, c2, e = [2]float64{v[0], v[1]}, [2]float64{v[2], v[3]}, [2]float64{v[2], v[3]}
		}
		p.cur = e
		p.segs = append(p.segs, pathSeg{op: pathCubic, pts: [3][2]float64{in.point(c1[0], c1[1]), in.point(c2[0], c2[1]), in.point(e[0], e[1])}})
	case "h":
		if p.hasPoint {
			p.segs = append(p.segs, pathSeg{op: pathClose})
			p.cur = p.start
		}
	case "re":
		if v, ok := nums(a, 4); ok {
			x, y, w, h := v[0], v[1], v[2], v[3]
			p.segs = append(p.segs,
				pathSeg{op: pathMove, pts: [3][2]float64{in.point(x, y)}},
				pathSeg{op: pathLine, pts: [3][2]float64{in.point(x+w, y)}},
				pathSeg{op: pathLine, pts: [3][2]float64{in.point(x+w, y+h)}},
				pathSeg{op: pathLine, pts: [3][2]float64{in.point(x, y+h)}},
				pathSeg{op: pathClose})
			p.cur, p.start, p.hasPoint = [2]float64{x, y}, [2]float64{x, y}, true
		}

	// Path painting.
	case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*", "n":
		if op.Name == "s" || op.Name == "b" || op.Name == "b*" {
			in.do(Op{Name: "h"}, res)
		}
		if len(p.segs) > 0 {
			switch op.Name {
			case "f", "F":
				in.dev.fillPath(p, false, &in.gs)
			case "f*":
				in.dev.fillPath(p, true, &in.gs)
			case "B", "b":
				in.dev.fillPath(p, false, &in.gs)
				in.dev.strokePath(p, &in.gs)
			case "B*", "b*":
				in.dev.fillPath(p, true, &in.gs)
				in.dev.strokePath(p, &in.gs)
			case "S", "s":
				in.dev.strokePath(p, &in.gs)
			}
			if in.clipPending != 0 {
				in.dev.clipPath(p, in.clipPending == 2, &in.gs)
			}
		}
		in.clipPending = 0
		p.reset()
	case "W":
		in.clipPending = 1
	case "W*":
		in.clipPending = 2

	// Color.
	case "CS", "cs":
		cs := &in.gs.fill
		if op.Name == "CS" {
			cs = &in.gs.stroke
		}
		if len(a) >= 1 {
			if n, ok := a[len(a)-1].(Name); ok {
				in.setColorSpace(cs, n, res)
			}
		}
	case "SC", "SCN", "sc", "scn":
		cs := &in.gs.fill
		if op.Name[0] == 'S' {
			cs = &in.gs.stroke
		}
		var comps []float64
		for _, o := range a {
			switch v := o.(type) {
			case Name:
				cs.pattern = v
			default:
				if f, ok := Num(v); ok {
					comps = append(comps, f)
				}
			}
		}
		if len(comps) > 0 {
			cs.comps = comps
		}
	case "G", "g":
		cs := &in.gs.fill
		if op.Name == "G" {
			cs = &in.gs.stroke
		}
		if v, ok := nums(a, 1); ok {
			*cs = colorState{space: Name("DeviceGray"), comps: v}
		}
	case "RG", "rg":
		cs := &in.gs.fill
		if op.Name == "RG" {
			cs = &in.gs.stroke
		}
		if v, ok := nums(a, 3); ok {
			*cs = colorState{space: Name("DeviceRGB"), comps: v}
		}
	case "K", "k":
		cs := &in.gs.fill
		if op.Name == "K" {
			cs = &in.gs.stroke
		}
		if v, ok := nums(a, 4); ok {
			*cs = colorState{space: Name("DeviceCMYK"), comps: v}
		}

	// Text.
	case "BT":
		in.tm, in.tlm, in.inText = Identity, Identity, true
	case "ET":
		in.inText = false
		if in.gs.render >= 4 && in.clipPending == 0 {
			in.dev.clipPath(nil, false, &in.gs) // end of text clip
		}
	case "Tc":
		if v, ok := nums(a, 1); ok {
			in.gs.charSpace = v[0]
		}
	case "Tw":
		if v, ok := nums(a, 1); ok {
			in.gs.wordSpace = v[0]
		}
	case "Tz":
		if v, ok := nums(a, 1); ok {
			in.gs.hScale = v[0] / 100
		}
	case "TL":
		if v, ok := nums(a, 1); ok {
			in.gs.leading = v[0]
		}
	case "Tr":
		if v, ok := nums(a, 1); ok {
			in.gs.render = int(v[0]) & 7
		}
	case "Ts":
		if v, ok := nums(a, 1); ok {
			in.gs.rise = v[0]
		}
	case "Tf":
		if len(a) >= 2 {
			n, _ := a[len(a)-2].(Name)
			size, _ := Num(a[len(a)-1])
			in.gs.fontSize = size
			in.gs.font = in.font(res, n)
		}
	case "Td":
		if v, ok := nums(a, 2); ok {
			in.tlm = Matrix{1, 0, 0, 1, v[0], v[1]}.Mul(in.tlm)
			in.tm = in.tlm
		}
	case "TD":
		if v, ok := nums(a, 2); ok {
			in.gs.leading = -v[1]
			in.tlm = Matrix{1, 0, 0, 1, v[0], v[1]}.Mul(in.tlm)
			in.tm = in.tlm
		}
	case "Tm":
		if v, ok := nums(a, 6); ok {
			in.tlm = Matrix{v[0], v[1], v[2], v[3], v[4], v[5]}
			in.tm = in.tlm
		}
	case "T*":
		in.nextLine()
	case "Tj":
		if len(a) >= 1 {
			if s, ok := a[len(a)-1].(String); ok {
				in.show([]byte(s), res)
			}
		}
	case "'":
		in.nextLine()
		if len(a) >= 1 {
			if s, ok := a[len(a)-1].(String); ok {
				in.show([]byte(s), res)
			}
		}
	case "\"":
		if len(a) >= 3 {
			in.gs.wordSpace, _ = Num(a[0])
			in.gs.charSpace, _ = Num(a[1])
			in.nextLine()
			if s, ok := a[2].(String); ok {
				in.show([]byte(s), res)
			}
		}
	case "TJ":
		if len(a) >= 1 {
			arr, _ := a[len(a)-1].(Array)
			for _, e := range arr {
				switch v := e.(type) {
				case String:
					in.show([]byte(v), res)
				default:
					if n, ok := Num(v); ok {
						in.adjust(n)
					}
				}
			}
		}

	// XObjects, images, shadings.
	case "Do":
		if len(a) >= 1 {
			if n, ok := a[len(a)-1].(Name); ok {
				in.xobject(in.res(res, "XObject", n), res)
			}
		}
	case "BI":
		if len(a) == 1 {
			if s, ok := a[0].(*Stream); ok {
				in.dev.image(&in.gs, s, res)
			}
		}
	case "sh":
		if len(a) >= 1 {
			if n, ok := a[len(a)-1].(Name); ok {
				if sh := in.r.Resolve(in.res(res, "Shading", n)); sh != nil {
					in.dev.shade(&in.gs, sh, res)
				}
			}
		}

	// Marked content.
	case "BDC":
		at := actualText{}
		if len(a) >= 2 && len(in.actual) < maxMarkedDepth {
			switch v := a[1].(type) {
			case Dict:
				at.text, at.active = in.actualTextOf(v)
			case Name:
				if props, ok := in.r.Resolve(in.res(res, "Properties", v)).(Dict); ok {
					at.text, at.active = in.namedActualText(props)
				}
			}
		}
		in.beginMarked(at)
	case "BMC":
		in.beginMarked(actualText{})
	case "EMC":
		if in.actualOver > 0 {
			in.actualOver--
		} else if n := len(in.actual); n > 0 {
			in.actualTop = in.actual[n-1].prevTop
			in.actual = in.actual[:n-1]
		}
	case "d0", "d1":
		// Type 3 glyph metrics: nothing to track.
	}
}

// actualTextOf returns the /ActualText of a property list, if it has one.
func (in *interp) actualTextOf(props Dict) (string, bool) {
	if s, ok := in.r.Resolve(props["ActualText"]).(String); ok {
		return actualTextString(s), true
	}
	return "", false
}

// namedActualText is actualTextOf for a property list named in the
// resources, decoded once per pass and keyed by the dictionary's identity
// (as directFont): one list may open any number of spans (#404).
func (in *interp) namedActualText(props Dict) (string, bool) {
	p := reflect.ValueOf(props).Pointer()
	if e, ok := in.props[p]; ok {
		return e.text, e.ok
	}
	text, ok := in.actualTextOf(props)
	if in.props == nil {
		in.props = map[uintptr]propsText{}
	}
	in.props[p] = propsText{props, text, ok}
	return text, ok
}

// propsText is the /ActualText of property list d.
type propsText struct {
	d    Dict
	text string
	ok   bool
}

// beginMarked opens a marked-content span. show reads the innermost span
// with /ActualText through actualTop in constant time (#405).
func (in *interp) beginMarked(at actualText) {
	if len(in.actual) >= maxMarkedDepth {
		in.actualOver++
		return
	}
	at.prevTop = in.actualTop
	in.actual = append(in.actual, at)
	if at.active {
		in.actualTop = len(in.actual)
	}
}

func (in *interp) nextLine() {
	in.tlm = Matrix{1, 0, 0, 1, 0, -in.gs.leading}.Mul(in.tlm)
	in.tm = in.tlm
}

func (in *interp) adjust(n float64) {
	f := in.gs.font
	d := -n / 1000 * in.gs.fontSize
	if f != nil && f.vertical {
		in.tm = Matrix{1, 0, 0, 1, 0, d}.Mul(in.tm)
		return
	}
	in.tm = Matrix{1, 0, 0, 1, d * in.gs.hScale, 0}.Mul(in.tm)
}

func (in *interp) font(res Dict, n Name) *font {
	o := in.res(res, "Font", n)
	key := o
	if _, ok := o.(Ref); !ok {
		key = n // direct font dictionaries: cache per name and resources
		if o == nil {
			return defaultFont()
		}
		if d, ok := o.(Dict); ok {
			return in.directFont(d)
		}
	}
	if f, ok := in.fonts[key]; ok {
		return f
	}
	f := in.r.cachedFont(o, in.ps)
	in.fonts[key] = f
	return f
}

// directFont loads a direct font dictionary once per interpreter pass.
// It is keyed by the dictionary's identity; the entry holds d, so its
// address cannot be reused while the cache lives. Loading a font again on
// every Tf or gs costs its whole /W walk (#396).
func (in *interp) directFont(d Dict) *font {
	p := reflect.ValueOf(d).Pointer()
	if e, ok := in.direct[p]; ok {
		return e.f
	}
	f := in.r.loadFont(d, in.ps)
	if in.direct == nil {
		in.direct = map[uintptr]directFont{}
	}
	in.direct[p] = directFont{d, f}
	return f
}

// show draws a string with the current font.
func (in *interp) show(s []byte, res Dict) {
	gs := &in.gs
	f := gs.font
	if f == nil {
		f = defaultFont()
		gs.font = f
	}
	in.codes = f.codes(s, in.codes)
	var at *actualText
	if in.actualTop > 0 {
		at = &in.actual[in.actualTop-1]
	}
	pos := 0
	for _, c := range in.codes {
		raw := s[pos : pos+c.n]
		pos += c.n
		fm := f.fontMatrix
		var trm Matrix
		if f.vertical {
			_, vx, vy := f.vmetrics(c)
			trm = Matrix{gs.fontSize * gs.hScale, 0, 0, gs.fontSize, -vx / 1000 * gs.fontSize, -vy/1000*gs.fontSize + gs.rise}.Mul(in.tm).Mul(gs.ctm)
		} else {
			trm = Matrix{gs.fontSize * gs.hScale, 0, 0, gs.fontSize, 0, gs.rise}.Mul(in.tm).Mul(gs.ctm)
		}
		g := glyphInfo{font: f, code: c, trm: fm.Mul(trm), tsm: trm}
		w := f.width(c)
		if f.subtype == "Type3" {
			wx, _ := f.fontMatrix.ApplyVector(w, 0)
			g.advance = wx
		} else {
			g.advance = w / 1000
		}
		g.space = c.n == 1 && c.code == 32
		if at != nil {
			if !at.emitted {
				g.text, at.emitted = at.text, true
			}
			g.actual = true
		} else {
			g.text = f.unicode(c, raw)
		}
		in.dev.glyph(gs, &g)
		if f.subtype == "Type3" && in.dev.type3() {
			in.type3Glyph(f, c, g.trm, res)
		}
		// Advance.
		if f.vertical {
			w1, _, _ := f.vmetrics(c)
			ty := w1/1000*gs.fontSize + gs.charSpace
			if g.space {
				ty += gs.wordSpace
			}
			in.tm = Matrix{1, 0, 0, 1, 0, ty}.Mul(in.tm)
			continue
		}
		tx := g.advance*gs.fontSize + gs.charSpace
		if g.space {
			tx += gs.wordSpace
		}
		in.tm = Matrix{1, 0, 0, 1, tx * gs.hScale, 0}.Mul(in.tm)
	}
}

func (in *interp) type3Glyph(f *font, c charCode, trm Matrix, res Dict) {
	name := f.enc[c.code&0xff]
	o := f.charProcs[Name(name)]
	proc, ok := in.r.Resolve(o).(*Stream)
	if !ok {
		return
	}
	// A procedure that shows its own glyph is a malformed file, skipped
	// silently like a form that draws itself; only the depth limit is
	// reported.
	ref, _ := o.(Ref)
	if ref.Num != 0 {
		if in.forms[ref] {
			return
		}
		in.forms[ref] = true
		defer delete(in.forms, ref)
	}
	if in.depth > maxType3Depth {
		in.fail(errType3Depth)
		return
	}
	data, ok := in.stream(proc)
	if !ok {
		return
	}
	r := f.t3Resources
	if r == nil {
		r = res
	}
	saved := in.gs
	savedTm, savedTlm, savedText := in.tm, in.tlm, in.inText
	savedPath := in.path
	in.path = path{}
	in.save()
	in.gs.ctm = trm
	in.inText = false
	in.run(data, r)
	in.restore()
	in.gs = saved
	in.tm, in.tlm, in.inText = savedTm, savedTlm, savedText
	in.path = savedPath
}

func (in *interp) xobject(o Object, res Dict) {
	s, ok := in.r.Resolve(o).(*Stream)
	if !ok {
		return
	}
	switch st, _ := in.r.Resolve(s.Dict["Subtype"]).(Name); st {
	case "Image":
		in.dev.image(&in.gs, s, res)
	case "Form", "":
		if st == "" && s.Dict["BBox"] == nil {
			return
		}
		ref, _ := o.(Ref)
		if ref.Num != 0 {
			if in.forms[ref] {
				return // a form that draws itself
			}
			in.forms[ref] = true
			defer delete(in.forms, ref)
		}
		in.form(s, res)
	}
}

func (in *interp) form(s *Stream, res Dict) {
	data, ok := in.stream(s)
	if !ok {
		return
	}
	fres, ok := in.r.Resolve(s.Dict["Resources"]).(Dict)
	if !ok {
		fres = res
	}
	in.save()
	if m, ok := matrixOf(in.r.Resolve(s.Dict["Matrix"])); ok {
		in.gs.ctm = m.Mul(in.gs.ctm)
	}
	bbox, hasBBox := in.r.RectOf(s.Dict["BBox"])
	if hasBBox {
		var p path
		pt := func(x, y float64) [2]float64 {
			dx, dy := in.gs.ctm.Apply(x, y)
			return [2]float64{dx, dy}
		}
		p.segs = []pathSeg{
			{op: pathMove, pts: [3][2]float64{pt(bbox.X0, bbox.Y0)}},
			{op: pathLine, pts: [3][2]float64{pt(bbox.X1, bbox.Y0)}},
			{op: pathLine, pts: [3][2]float64{pt(bbox.X1, bbox.Y1)}},
			{op: pathLine, pts: [3][2]float64{pt(bbox.X0, bbox.Y1)}},
			{op: pathClose},
		}
		in.dev.clipPath(&p, false, &in.gs)
	}
	group := false
	if g, ok := in.r.Resolve(s.Dict["Group"]).(Dict); ok {
		if st, _ := in.r.Resolve(g["S"]).(Name); st == "Transparency" {
			group = in.dev.beginGroup(&in.gs, s, bbox, fres)
		}
	}
	savedTm, savedTlm, savedText := in.tm, in.tlm, in.inText
	savedPath := in.path
	in.path = path{}
	in.run(data, fres)
	in.tm, in.tlm, in.inText = savedTm, savedTlm, savedText
	in.path = savedPath
	if group {
		in.dev.endGroup(&in.gs)
	}
	in.restore()
}

// extGState is an ExtGState dictionary parsed once per interpreter pass:
// the settings it makes, in the order found. The entry holds d, so its
// address cannot be reused while the cache lives (as for directFont).
type extGState struct {
	d   Dict
	set []func(in *interp)
}

// extGState applies an ExtGState dictionary (gs). The dictionary is parsed
// once per pass, keyed by its identity: parsing it again on every gs costs
// work in proportion to the dictionary and its /D array (#408).
func (in *interp) extGState(o Object, res Dict) {
	d, ok := o.(Dict)
	if !ok {
		return
	}
	p := reflect.ValueOf(d).Pointer()
	e, ok := in.extGS[p]
	if !ok {
		e = extGState{d, in.parseExtGState(d)}
		if in.extGS == nil {
			in.extGS = map[uintptr]extGState{}
		}
		in.extGS[p] = e
	}
	for _, f := range e.set {
		f(in)
	}
}

// parseExtGState returns the settings an ExtGState dictionary makes.
func (in *interp) parseExtGState(d Dict) []func(in *interp) {
	r := in.r
	var set []func(in *interp)
	for k, v := range d {
		v = r.Resolve(v)
		switch k {
		case "LW":
			if f, ok := Num(v); ok {
				f = math.Abs(f)
				set = append(set, func(in *interp) { in.gs.lineWidth = f })
			}
		case "LC":
			if f, ok := Num(v); ok {
				set = append(set, func(in *interp) { in.gs.lineCap = int(f) })
			}
		case "LJ":
			if f, ok := Num(v); ok {
				set = append(set, func(in *interp) { in.gs.lineJoin = int(f) })
			}
		case "ML":
			if f, ok := Num(v); ok {
				set = append(set, func(in *interp) { in.gs.miterLimit = f })
			}
		case "D":
			if a, ok := v.(Array); ok && len(a) >= 2 {
				arr, _ := r.Resolve(a[0]).(Array)
				var dash []float64 // shared by every gstate it is set in: never changed in place
				for _, e := range arr {
					if len(dash) == maxDash {
						break
					}
					if f, ok := Num(r.Resolve(e)); ok && f >= 0 {
						dash = append(dash, f)
					}
				}
				phase, _ := Num(r.Resolve(a[1]))
				set = append(set, func(in *interp) { in.gs.dash, in.gs.dashPhase = dash, phase })
			}
		case "CA":
			if f, ok := Num(v); ok {
				f = clamp01(f)
				set = append(set, func(in *interp) { in.gs.strokeAlpha = f })
			}
		case "ca":
			if f, ok := Num(v); ok {
				f = clamp01(f)
				set = append(set, func(in *interp) { in.gs.fillAlpha = f })
			}
		case "BM":
			switch b := v.(type) {
			case Name:
				set = append(set, func(in *interp) { in.gs.blend = b })
			case Array:
				if len(b) > 0 {
					n, _ := r.Resolve(b[0]).(Name)
					set = append(set, func(in *interp) { in.gs.blend = n })
				}
			}
		case "SMask":
			if n, ok := v.(Name); ok && n == "None" {
				set = append(set, func(in *interp) { in.gs.softMask = nil })
			} else if sd, ok := v.(Dict); ok {
				set = append(set, func(in *interp) { in.gs.softMask = smaskState{dict: sd, ctm: in.gs.ctm} })
			}
		case "Font":
			if a, ok := v.(Array); ok && len(a) >= 2 {
				var f *font
				if d, ok := a[0].(Dict); ok {
					f = in.directFont(d)
				} else {
					f = in.r.cachedFont(a[0], in.ps)
				}
				size, _ := Num(r.Resolve(a[1]))
				set = append(set, func(in *interp) { in.gs.font, in.gs.fontSize = f, size })
			}
		case "OP", "op":
			if b, ok := v.(bool); ok {
				set = append(set, func(in *interp) { in.gs.overprint = b })
			}
		case "TK":
			if b, ok := v.(bool); ok {
				set = append(set, func(in *interp) { in.gs.knockout = b })
			}
		}
	}
	return set
}

// smaskState is a soft mask with the CTM in effect when it was set.
type smaskState struct {
	dict Dict
	ctm  Matrix
}

func clamp01(v float64) float64 {
	if v < 0 || v != v {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func (in *interp) setColorSpace(cs *colorState, n Name, res Dict) {
	var space Object = n
	switch n {
	case "DeviceGray", "DeviceRGB", "DeviceCMYK", "Pattern", "G", "RGB", "CMYK":
		if full, ok := inlineNames[n]; ok {
			space = full
		}
	default:
		if o := in.r.Resolve(in.res(res, "ColorSpace", n)); o != nil {
			space = o
		}
	}
	cs.space = space
	cs.pattern = ""
	cs.comps = initialColor(in.r, space)
}

// initialColor is the color a newly set color space starts with.
func initialColor(r *Reader, space Object) []float64 {
	switch s := space.(type) {
	case Name:
		switch s {
		case "DeviceRGB", "CalRGB":
			return []float64{0, 0, 0}
		case "DeviceCMYK":
			return []float64{0, 0, 0, 1}
		case "Pattern":
			return nil
		}
	case Array:
		if len(s) == 0 {
			break
		}
		fam, _ := r.Resolve(s[0]).(Name)
		switch fam {
		case "CalRGB", "Lab":
			return []float64{0, 0, 0}
		case "ICCBased":
			if len(s) > 1 {
				if st, ok := r.Resolve(s[1]).(*Stream); ok {
					n, _ := Int(r.Resolve(st.Dict["N"]))
					if n == 3 {
						return []float64{0, 0, 0}
					}
					if n == 4 {
						return []float64{0, 0, 0, 1}
					}
				}
			}
		case "Indexed", "I":
			return []float64{0}
		case "Separation":
			return []float64{1}
		case "DeviceN":
			if len(s) > 1 {
				names, _ := r.Resolve(s[1]).(Array)
				out := make([]float64, min(len(names), maxDeviceN))
				for i := range out {
					out[i] = 1
				}
				return out
			}
		case "Pattern":
			return nil
		}
	}
	return []float64{0}
}
