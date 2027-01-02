package subtitle

import (
	"cmp"
	"encoding/xml"
	"fmt"
	"image/color"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// TTML (Timed Text Markup Language, W3C), in the form that streams and
// broadcasters use: the text profile of IMSC 1, and EBU-TT-D. A document is a
// tree whose elements have times, styles and regions of the picture, all of
// which pass on to what is inside.

const (
	maxDepth  = 64       // of elements
	maxLooks  = 10000    // and as many regions
	maxPieces = 1 << 19  // pieces of text in a document
	maxShown  = 256      // pieces that are on screen together in a region
	maxClock  = 1e9      // seconds that a time can be
	maxOut    = 64 << 20 // bytes of all cues: a text that stays is in each one of its time
)

// ttmlStyle is what is said of the look of an element, as written. Maps are
// not changed once they are made.
type ttmlStyle map[string]string

// The attributes that are read, by their local names. Those of the regions
// don't pass on.
var ttmlStyles = map[string]bool{
	"color": true, "backgroundColor": true, "fontFamily": true, "fontSize": true, "fontStyle": true, "fontWeight": true,
	"textDecoration": true, "textOutline": true, "textAlign": true, "visibility": true, "display": true, "ruby": true,
	"origin": true, "extent": true, "displayAlign": true, "position": true,
}

var ttmlInherits = []string{"color", "fontFamily", "fontSize", "fontStyle", "fontWeight", "textDecoration", "textOutline", "textAlign", "visibility"}

// ttmlElement is one that is open.
type ttmlElement struct {
	name       string
	look       ttmlStyle // that text in it has
	region     string
	begin, end time.Duration
	seq        bool          // its children follow each other
	next       time.Duration // where the next child begins then
	keep       bool          // blanks as they are
	hidden     bool
	back       string  // backgroundColor, which doesn't pass on but lies behind what is inside
	size       float64 // of the font, as a part of the picture's height; 0: not said
}

// ttmlPiece is a text with one style and one time.
type ttmlPiece struct {
	begin, end time.Duration
	region     string
	p          int // the number of the paragraph
	text       string
	style      Style
	align      string
}

// ttmlNamed is a style with an ID, which can refer to others.
type ttmlNamed struct {
	look ttmlStyle
	refs []string
	full ttmlStyle // with those of refs, once it is known
	busy bool
}

type ttmlRegion struct {
	look       ttmlStyle
	begin, end time.Duration
}

// ttmlLook is what a Style is made of. Many pieces have the same.
type ttmlLook struct {
	back, color, outline, family, decoration, weight, slant string
	size                                                    float64
}

// ttmlReader reads a document.
type ttmlReader struct {
	p       *parser
	styles  map[string]*ttmlNamed
	regions map[string]*ttmlRegion
	stack   []ttmlElement
	pieces  []ttmlPiece
	title   strings.Builder
	paras   int
	count   int // styles and regions

	out  int // bytes of the cues
	made map[ttmlLook]Style

	frames, tick  float64 // per second, or 0 if the document doesn't say
	factor        float64 // of frames
	columns, rows float64 // cells
	width, height float64 // in pixels, or 0
}

const forever = time.Duration(math.MaxInt64)

// ttml reads a document into p, and returns its title.
func (p *parser) ttml(text string) (string, error) {
	d := xml.NewDecoder(strings.NewReader(text))
	// The text has been decoded, whatever its first line says.
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	r := &ttmlReader{p: p, styles: map[string]*ttmlNamed{}, regions: map[string]*ttmlRegion{},
		made: map[ttmlLook]Style{}, factor: 1, columns: 32, rows: 15}
	for {
		t, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%w: TTML: %w", ErrFormat, err)
		}
		switch t := t.(type) {
		case xml.StartElement:
			err = r.open(t)
		case xml.EndElement:
			if len(r.stack) == 0 || r.stack[len(r.stack)-1].name != t.Name.Local {
				err = fmt.Errorf("%w: TTML: </%.40s> closes nothing", ErrFormat, t.Name.Local)
				break
			}
			r.close()
		case xml.CharData:
			err = r.chars(string(t))
		}
		if err != nil {
			return "", err
		}
	}
	if len(r.stack) > 0 {
		return "", fmt.Errorf("%w: TTML: the document is cut off", ErrFormat)
	}
	r.cues()
	return strings.Join(strings.Fields(r.title.String()), " "), p.err
}

func (r *ttmlReader) top() *ttmlElement { return &r.stack[len(r.stack)-1] }

func (r *ttmlReader) inside(name string) bool {
	return slices.ContainsFunc(r.stack, func(e ttmlElement) bool { return e.name == name })
}

// open begins an element.
func (r *ttmlReader) open(t xml.StartElement) error {
	name := t.Name.Local
	if len(r.stack) == 0 && name != "tt" {
		return fmt.Errorf("%w: TTML: a document of <%.40s>", ErrFormat, name)
	}
	if len(r.stack) >= maxDepth {
		return fmt.Errorf("%w: TTML: elements within elements", ErrTooLarge)
	}
	var e ttmlElement
	if len(r.stack) > 0 {
		e = *r.top()
		e.seq, e.next = false, 0
	} else {
		e.end = forever
	}
	e.name = name
	own := ttmlStyle{}
	var id, begin, end, dur string
	var refs []string
	for _, a := range t.Attr {
		switch k := a.Name.Local; {
		case k == "id":
			id = a.Value
		case k == "space":
			e.keep = a.Value == "preserve"
		case name == "tt" && r.parameter(k, a.Value):
		case k == "begin":
			begin = a.Value
		case k == "end":
			end = a.Value
		case k == "dur":
			dur = a.Value
		case k == "timeContainer":
			e.seq = a.Value == "seq"
		case k == "region":
			e.region = a.Value
		case k == "style":
			refs = strings.Fields(a.Value)
		case ttmlStyles[k] && len(a.Value) <= 1000:
			own[k] = a.Value
		}
	}
	switch {
	case name == "style":
		if n := len(r.stack); n > 0 && r.top().name == "region" {
			// It belongs to the region.
			g := r.regions[r.top().region]
			if g != nil {
				g.look = merged(g.look, r.look(own, refs))
			}
		} else if id != "" {
			if r.count++; r.count > maxLooks {
				return fmt.Errorf("%w: TTML: styles", ErrTooLarge)
			}
			r.styles[id] = &ttmlNamed{look: own, refs: refs}
		}
	case name == "region" && r.inside("layout"):
		if r.count++; r.count > maxLooks {
			return fmt.Errorf("%w: TTML: regions", ErrTooLarge)
		}
		g := &ttmlRegion{look: r.look(own, refs)}
		g.begin, g.end = r.times(&ttmlElement{end: forever}, begin, end, dur)
		r.regions[id] = g
		e.region = id
	default:
		e.begin, e.end = r.times(&e, begin, end, dur)
		look := r.look(own, refs)
		if name == "metadata" || look["display"] == "none" || strings.HasPrefix(look["ruby"], "text") || look["ruby"] == "delimiter" {
			e.hidden = true
		}
		if v := look["backgroundColor"]; v != "" && (name == "p" || name == "span") {
			e.back = v
		}
		if v := look["fontSize"]; v != "" {
			e.size = r.fontSize(v, e.size)
		}
		if len(look) > 0 {
			all := ttmlStyle{}
			for _, k := range ttmlInherits {
				if v := first(look[k], e.look[k]); v != "" {
					all[k] = v
				}
			}
			e.look = all
		}
		if n := len(r.stack); n > 0 && r.top().seq {
			e.begin, e.end = r.follow(begin, end, dur)
		}
	}
	r.stack = append(r.stack, e)
	switch name {
	case "p":
		r.paras++
	case "br":
		return r.text("\n")
	}
	return nil
}

// first returns a, or b if a is not set.
func first[T comparable](a, b T) T {
	var none T
	if a != none {
		return a
	}
	return b
}

// close ends the innermost element.
func (r *ttmlReader) close() {
	e := *r.top()
	r.stack = r.stack[:len(r.stack)-1]
	if len(r.stack) > 0 && r.top().seq {
		r.top().next = e.end
	}
}

// parameter reads an attribute of the document that isn't a style.
func (r *ttmlReader) parameter(k, v string) bool {
	two := func() (a, b float64, ok bool) {
		f := strings.Fields(strings.ReplaceAll(v, "px", ""))
		if len(f) != 2 {
			return 0, 0, false
		}
		a, err1 := strconv.ParseFloat(f[0], 64)
		b, err2 := strconv.ParseFloat(f[1], 64)
		return a, b, err1 == nil && err2 == nil && a > 0 && b > 0 && a < 1e6 && b < 1e6
	}
	switch k {
	case "frameRate":
		if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 && n <= 1e6 {
			r.frames = n
		}
	case "frameRateMultiplier":
		if a, b, ok := two(); ok {
			r.factor = a / b
		}
	case "tickRate":
		if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 && n <= 1e12 {
			r.tick = n
		}
	case "cellResolution":
		if a, b, ok := two(); ok && a >= 1 && b >= 1 {
			r.columns, r.rows = a, b
		}
	case "extent":
		if a, b, ok := two(); ok && strings.Contains(v, "px") {
			r.width, r.height = a, b
		}
	default:
		return false
	}
	return true
}

func merged(over, under ttmlStyle) ttmlStyle {
	if len(under) == 0 {
		return over
	}
	out := ttmlStyle{}
	for k, v := range under {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

// look joins an element's own style and those that it refers to, of which the
// later ones count more.
func (r *ttmlReader) look(own ttmlStyle, refs []string) ttmlStyle {
	if len(refs) == 0 {
		return own
	}
	out := ttmlStyle{}
	for _, id := range refs {
		for k, v := range r.named(id, 0) {
			out[k] = v
		}
	}
	for k, v := range own {
		out[k] = v
	}
	return out
}

func (r *ttmlReader) named(id string, depth int) ttmlStyle {
	n := r.styles[id]
	if n == nil || n.busy || depth > 32 {
		return nil
	}
	if n.full == nil {
		n.busy = true
		n.full = ttmlStyle{}
		for _, id := range n.refs {
			for k, v := range r.named(id, depth+1) {
				n.full[k] = v
			}
		}
		for k, v := range n.look {
			n.full[k] = v
		}
		n.busy = false
	}
	return n.full
}

// rate is how many frames a second has.
func (r *ttmlReader) rate() float64 { return first(r.frames, 30) * r.factor }

// times returns when an element within e's time is there.
func (r *ttmlReader) times(e *ttmlElement, begin, end, dur string) (time.Duration, time.Duration) {
	return r.span(e.begin, e.begin, e.end, begin, end, dur)
}

// follow is times for a child of an element whose children follow each other.
// Text and elements without a time of their own take none then.
func (r *ttmlReader) follow(begin, end, dur string) (time.Duration, time.Duration) {
	e := r.top()
	from := max(e.next, e.begin)
	a, b := r.span(from, from, e.end, begin, end, dur)
	if end == "" && dur == "" {
		b = a
	}
	return a, b
}

// span returns a time that counts from zero, within from and to.
func (r *ttmlReader) span(zero, from, to time.Duration, begin, end, dur string) (time.Duration, time.Duration) {
	a, b := from, to
	if t, ok := r.clock(begin); ok {
		a = max(add(zero, t), from)
	}
	if t, ok := r.clock(end); ok {
		b = min(b, add(zero, t))
	}
	if t, ok := r.clock(dur); ok {
		b = min(b, add(a, t))
	}
	return a, max(a, b)
}

func add(a, b time.Duration) time.Duration {
	if a > forever-b {
		return forever
	}
	return a + b
}

// clock reads a time: hours:minutes:seconds, with a fraction or with frames
// behind them, or a number with a unit.
func (r *ttmlReader) clock(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s[0] < '0' || s[0] > '9' {
		return 0, false
	}
	secs := func(f float64) (time.Duration, bool) {
		if !(f >= 0 && f < maxClock) {
			return 0, false
		}
		whole, part := math.Modf(f)
		return time.Duration(whole)*time.Second + time.Duration(math.Round(part*1e9)), true
	}
	if parts := strings.Split(s, ":"); len(parts) >= 3 && len(parts) <= 4 {
		sum := 0.0
		for i, p := range parts {
			if i == 3 {
				p, _, _ = strings.Cut(p, ".") // and the parts of a frame
			}
			v, err := strconv.ParseFloat(p, 64)
			if err != nil || !(v >= 0 && v < 1e15) {
				return 0, false
			}
			sum += v * [...]float64{3600, 60, 1, 1 / r.rate()}[i]
		}
		return secs(sum)
	}
	n := strings.IndexFunc(s, func(c rune) bool { return (c < '0' || c > '9') && c != '.' })
	if n < 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(s[:n], 64)
	if err != nil {
		return 0, false
	}
	switch s[n:] {
	case "h":
		v *= 3600
	case "m":
		v *= 60
	case "s":
	case "ms":
		v /= 1000
	case "f":
		v /= r.rate()
	case "t":
		switch {
		case r.tick > 0:
			v /= r.tick
		case r.frames > 0:
			v /= r.rate()
		}
	default:
		return 0, false
	}
	return secs(v)
}

// chars takes the text between tags.
func (r *ttmlReader) chars(s string) error {
	if len(r.stack) == 0 {
		return nil
	}
	e := r.top()
	if e.name == "title" && r.title.Len() < 1000 {
		r.title.WriteString(s[:min(len(s), 1000)])
	}
	if e.name != "p" && e.name != "span" || e.seq {
		return nil
	}
	if !e.keep {
		// Blanks and line ends become one blank; those at the ends of
		// lines go in the end.
		f := strings.Fields(s)
		t := strings.Join(f, " ")
		if t == "" {
			t = " "
		} else {
			if strings.ContainsAny(s[:1], " \t\n\r") {
				t = " " + t
			}
			if strings.ContainsAny(s[len(s)-1:], " \t\n\r") {
				t += " "
			}
		}
		s = t
	}
	return r.text(s)
}

// text adds text where the innermost element is.
func (r *ttmlReader) text(s string) error {
	e := r.top()
	if s == "" || e.hidden || e.begin >= e.end || e.look["visibility"] == "hidden" || !r.inside("p") {
		return nil
	}
	if len(r.pieces) >= maxPieces {
		return fmt.Errorf("%w: TTML: pieces of text", ErrTooLarge)
	}
	look, size := e.look, e.size
	if g := r.regions[e.region]; g != nil {
		look = merged(look, g.look) // it passes on to what is shown in it
		if v := g.look["fontSize"]; v != "" && size == 0 {
			size = r.fontSize(v, 0)
		}
	}
	r.pieces = append(r.pieces, ttmlPiece{begin: e.begin, end: e.end, region: e.region, p: r.paras, text: s, style: r.style(e.back, size, look), align: look["textAlign"]})
	return nil
}

// style returns the Style for what is said of an element.
func (r *ttmlReader) style(back string, size float64, l ttmlStyle) Style {
	k := ttmlLook{back, l["color"], l["textOutline"], l["fontFamily"], l["textDecoration"], l["fontWeight"], l["fontStyle"], size}
	s, ok := r.made[k]
	if !ok {
		s = k.style()
		r.made[k] = s
	}
	return s
}

func (l ttmlLook) style() Style {
	s := Style{
		Bold:   l.weight == "bold",
		Italic: l.slant == "italic" || l.slant == "oblique",
		Size:   l.size,
	}
	for _, d := range strings.Fields(l.decoration) {
		switch d {
		case "underline":
			s.Underline = true
		case "lineThrough":
			s.Strike = true
		}
	}
	s.Color, _ = ttmlColor(l.color)
	if l.back != "transparent" { // which is what it is without
		s.Back, _ = ttmlColor(l.back)
	}
	// "none", or a colour and how thick.
	if o := l.outline; o != "" && o != "none" {
		for _, f := range strings.Fields(o) {
			if c, ok := ttmlColor(f); ok {
				s.Outline = c
			}
		}
	}
	// A list of names, of which the generic ones leave the font to the
	// program.
	for _, f := range strings.SplitN(l.family, ",", 2) {
		f = strings.Trim(strings.TrimSpace(f), `"'`)
		switch f {
		case "default", "monospace", "sansSerif", "serif", "monospaceSansSerif", "monospaceSerif", "proportionalSansSerif", "proportionalSerif", "":
		default:
			s.Font = f
		}
		break
	}
	return s
}

// lineHeight is how high a line is, in sizes of its font.
const lineHeight = 1.2

// fontSize reads the size of a font as the height of a line, where that of the
// element around is given; 0 stands for the usual size, of one cell.
func (r *ttmlReader) fontSize(s string, around float64) float64 {
	usual := lineHeight / r.rows
	if around == 0 {
		around = usual
	}
	f := strings.Fields(s) // two are the width and the height
	if len(f) == 0 {
		return 0
	}
	v := f[len(f)-1]
	var size float64
	if n, ok := strings.CutSuffix(v, "%"); ok {
		p, err := strconv.ParseFloat(n, 64)
		if err != nil {
			return 0
		}
		size = around * p / 100
	} else if n, ok := strings.CutSuffix(v, "em"); ok {
		p, err := strconv.ParseFloat(n, 64)
		if err != nil {
			return 0
		}
		size = around * p
	} else if h, ok := r.length(v, false); ok {
		size = h * lineHeight
	}
	if !(size > 0.001 && size < 1) || math.Abs(size-usual) < 1e-6 {
		return 0
	}
	return size
}

// length reads a length as a part of the picture's width or height.
func (r *ttmlReader) length(s string, wide bool) (float64, bool) {
	n := strings.IndexFunc(s, func(c rune) bool { return (c < '0' || c > '9') && c != '.' && c != '-' && c != '+' })
	if n < 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(s[:n], 64)
	if err != nil {
		return 0, false
	}
	cells, pixels := r.rows, r.height
	if wide {
		cells, pixels = r.columns, r.width
	}
	switch s[n:] {
	case "%", "rw", "rh":
		v /= 100
	case "c":
		v /= cells
	case "px":
		if pixels == 0 {
			return 0, false
		}
		v /= pixels
	default:
		return 0, false
	}
	if !(v >= -1 && v <= 2) {
		return 0, false
	}
	return v, true
}

func ttmlColor(s string) (color.NRGBA, bool) {
	s = strings.TrimSpace(s)
	switch {
	case s == "transparent":
		return nrgba(0, 0, 0, 0), true
	case strings.HasPrefix(s, "#") && len(s) == 9:
		c, ok := htmlColor(s[:7])
		a, err := strconv.ParseUint(s[7:], 16, 8)
		return nrgba(c.R, c.G, c.B, uint8(a)), ok && err == nil
	case strings.HasPrefix(s, "#") && len(s) == 7:
		return htmlColor(s)
	case strings.HasPrefix(s, "rgb"):
		_, list, ok := strings.Cut(s, "(")
		list, _, ok2 := strings.Cut(list, ")")
		v := [4]uint8{3: 255}
		parts := strings.Split(list, ",")
		if !ok || !ok2 || len(parts) < 3 || len(parts) > 4 {
			return color.NRGBA{}, false
		}
		for i, p := range parts {
			n, err := strconv.ParseUint(strings.TrimSpace(p), 10, 8)
			if err != nil {
				return color.NRGBA{}, false
			}
			v[i] = uint8(n)
		}
		return nrgba(v[0], v[1], v[2], v[3]), true
	case s == "" || s[0] == '#':
		return color.NRGBA{}, false
	}
	if _, ok := namedColors[strings.ToLower(s)]; ok {
		return htmlColor(s)
	}
	return color.NRGBA{}, false
}

// cues makes the cues: in each region one for each stretch of time in which
// its text stays the same.
func (r *ttmlReader) cues() {
	byRegion := map[string][]int{}
	var names []string
	for i, p := range r.pieces {
		if byRegion[p.region] == nil {
			names = append(names, p.region)
		}
		byRegion[p.region] = append(byRegion[p.region], i)
	}
	for _, name := range names {
		if g := r.regions[name]; g != nil {
			if g.look["display"] == "none" || g.look["visibility"] == "hidden" {
				continue
			}
		}
		if !r.region(name, byRegion[name]) {
			return
		}
	}
}

// region makes the cues of a region from its pieces, which are in the order of
// the document.
func (r *ttmlReader) region(name string, list []int) bool {
	g := r.regions[name]
	from, to := time.Duration(0), forever
	if g != nil {
		from, to = g.begin, g.end
	}
	var edges []time.Duration
	for _, i := range list {
		p := &r.pieces[i]
		if p.begin, p.end = max(p.begin, from), min(p.end, to); p.begin < p.end {
			edges = append(edges, p.begin, p.end)
		}
	}
	slices.Sort(edges)
	edges = slices.Compact(edges)
	slices.SortStableFunc(list, func(a, b int) int { return cmp.Compare(r.pieces[a].begin, r.pieces[b].begin) })
	var on []int // pieces that are there, in the order of the document
	for n := 0; n+1 < len(edges); n++ {
		t := edges[n]
		on = slices.DeleteFunc(on, func(i int) bool { return r.pieces[i].end <= t })
		for len(list) > 0 && r.pieces[list[0]].begin <= t {
			i := list[0]
			list = list[1:]
			if r.pieces[i].end <= t {
				continue
			}
			if len(on) < maxShown {
				k, _ := slices.BinarySearch(on, i)
				on = slices.Insert(on, k, i)
			}
		}
		if len(on) == 0 {
			continue
		}
		c := Cue{Start: t, End: edges[n+1]}
		var b builder
		para := 0
		at := "" // the last byte so far
		for _, i := range on {
			p := &r.pieces[i]
			s := p.text
			if para != 0 && para != p.p {
				s = "\n" + s
			}
			if para == 0 {
				r.place(&c, g, p.align)
			}
			para = p.p
			// No blanks at the ends of lines.
			if at == "" || at == "\n" || at == " " {
				s = strings.TrimLeft(s, " ")
			}
			if s == "" {
				continue
			}
			at = s[len(s)-1:]
			b.add(s, p.style)
			if r.out += len(s) + 16; r.out > maxOut {
				r.p.err = fmt.Errorf("%w: TTML: texts that stay while others change", ErrTooLarge)
				return false
			}
		}
		b.finish(&c, &r.p.runsLeft)
		trimLines(&c)
		if k := len(r.p.cues) - 1; k >= 0 {
			// The same again, as where only something without text changed.
			if l := &r.p.cues[k]; l.End == c.Start && l.Text == c.Text && slices.Equal(l.Runs, c.Runs) && l.Align == c.Align && samePlace(l.Position, c.Position) {
				l.End = c.End
				continue
			}
		}
		if !r.p.add(c) {
			return false
		}
	}
	return true
}

func samePlace(a, b *Point) bool {
	return a == b || a != nil && b != nil && *a == *b
}

// trimLines takes the blanks before the ends of lines away.
func trimLines(c *Cue) {
	if !strings.Contains(c.Text, " \n") {
		return
	}
	before := false // only blanks lie between here and the end of a line
	if c.Runs == nil {
		c.Text, _ = trimEnds(c.Text, before)
		return
	}
	for i := len(c.Runs) - 1; i >= 0; i-- {
		c.Runs[i].Text, before = trimEnds(c.Runs[i].Text, before)
	}
	c.Runs = slices.DeleteFunc(c.Runs, func(r Run) bool { return r.Text == "" })
	var all strings.Builder
	for _, r := range c.Runs {
		all.WriteString(r.Text)
	}
	c.Text = all.String()
}

// trimEnds is trimLines for a part of a text, from its back. before says whether
// an end of a line follows, but for blanks, and is returned for the part before.
func trimEnds(s string, before bool) (string, bool) {
	b := make([]byte, len(s))
	k := len(b)
	for i := len(s) - 1; i >= 0; i-- {
		switch {
		case s[i] == '\n':
			before = true
		case s[i] != ' ':
			before = false
		case before:
			continue
		}
		k--
		b[k] = s[i]
	}
	return string(b[k:]), before
}

// place puts a cue where its region is. Without a region, or where that says
// nothing of its place, it goes to the bottom.
func (r *ttmlReader) place(c *Cue, g *ttmlRegion, align string) {
	c.Align = Bottom
	var look ttmlStyle
	if g != nil {
		look = g.look
	}
	column := 1
	switch align = first(align, look["textAlign"]); align {
	case "left", "start":
		column = 0
	case "right", "end":
		column = 2
	}
	two := func(s string) (x, y float64, ok bool) {
		f := strings.Fields(s)
		if len(f) != 2 {
			return 0, 0, false
		}
		x, ok1 := r.length(f[0], true)
		y, ok2 := r.length(f[1], false)
		return x, y, ok1 && ok2
	}
	x, y, placed := two(look["origin"])
	w, h, sized := two(look["extent"])
	if !sized {
		w, h = 1-x, 1-y
	}
	if p := look["position"]; p != "" && !placed {
		if x, y, placed = r.position(p, w, h); !placed {
			sized = false // of a kind that isn't read
		}
	}
	placed = placed || sized
	row := 0
	switch look["displayAlign"] {
	case "center":
		row = 1
	case "before", "":
		if placed || look["displayAlign"] != "" {
			row = 2
		}
	}
	if align == "" && placed {
		column = 0 // what TTML has when nothing is said
	}
	c.Align = Align(row*3 + column + 1)
	if !placed {
		return
	}
	limit := func(v float64) float64 { return max(min(v, 1), 0) }
	c.Position = &Point{limit(x + w*float64(column)/2), limit(y + h*float64(2-row)/2)}
}

// position reads where a region of a size is, as "center bottom" or "50% 90%".
// The forms with distances from an edge are not read.
func (r *ttmlReader) position(s string, w, h float64) (x, y float64, ok bool) {
	f := strings.Fields(s)
	if len(f) == 1 {
		f = append(f, "center")
	}
	if len(f) != 2 {
		return 0, 0, false
	}
	if f[0] == "top" || f[0] == "bottom" || f[1] == "left" || f[1] == "right" {
		f[0], f[1] = f[1], f[0]
	}
	part := func(s, low, high string, size float64, wide bool) (float64, bool) {
		switch s {
		case low:
			return 0, true
		case "center":
			return (1 - size) / 2, true
		case high:
			return 1 - size, true
		}
		v, ok := r.length(s, wide)
		if strings.HasSuffix(s, "%") {
			v *= 1 - size
		}
		return v, ok
	}
	x, ok1 := part(f[0], "left", "right", w, true)
	y, ok2 := part(f[1], "top", "bottom", h, false)
	return x, y, ok1 && ok2
}
