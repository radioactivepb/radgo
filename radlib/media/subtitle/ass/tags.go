package ass

import (
	"math"
	"math/bits"
	"strings"
)

// This file follows libass' ass_parse.c (ISC licence, see NOTICE), oddities
// of the tags included: scripts rely on them.

type effect uint8

const (
	noEffect    effect = iota
	karaoke            // the letters change colour at once
	karaokeFill        // the colour sweeps over the letters
	karaokeEdge        // the border appears
)

// look is what two letters must share to be drawn in one picture.
type look struct {
	font             *face // the font asked for
	size             float64
	c                [4]uint32
	be               int32
	blur             float64
	shadowX, shadowY float64
	frx, fry, frz    float64
	fax, fay         float64
	scaleX, scaleY   float64
	border           int32
	borderX, borderY float64
	spacing          float64
	italic, bold     int32
	underline        bool
	strikeout        bool
}

// state is where the tags of an event have got to.
type state struct {
	r  *Renderer
	sc *script

	now, length int32 // milliseconds since the event began, and in all
	style       *style

	look
	family   string
	encoding int32

	wrap     int32
	align    int32
	alignSet bool

	positioned bool
	posX, posY float64
	hasOrigin  bool
	orgX, orgY float64
	fixed      bool // other events don't push it away
	explicit   bool // has tags that place it in the picture

	clip        [4]float64 // x0, y0, x1, y1
	clipInverse bool
	clipPath    string
	hasClipPath bool
	clipScale   int32
	pathInverse bool

	fade    int32
	fadeSet bool

	drawing int32 // the scale of \p
	pbo     float64

	effect      effect
	effectTime  int32
	effectSkip  int32
	effectReset bool

	scroll             scrollKind
	scrollShift        float64
	scrollY0, scrollY1 float64

	// Script pixels to screen pixels, for positions and sizes, for borders and
	// shadows, and for blurs and depth.
	screen, edge, soft dvec

	base *style // the event's own
	next int64  // the time from which it may look different, now if it moves
}

type scrollKind uint8

const (
	noScroll scrollKind = iota
	scrollLeft
	scrollRight
	scrollUp
	scrollDown
)

const (
	blurMax = 100
	beMax   = 127
	maxArgs = 7

	maxNested = 8 // \t in \t
)

func mix(new, old, k float64) float64 { return (1-k)*old + new*k }

func (s *state) mixColour(i int, new uint32, k float64) {
	old := bits.ReverseBytes32(s.c[i])
	new = bits.ReverseBytes32(new)
	var v uint32
	for _, m := range [3]uint32{0xff0000, 0xff00, 0xff} {
		v |= uint32(toInt(mix(float64(new&m), float64(old&m), k))) & m
	}
	s.c[i] = bits.ReverseBytes32(v) | s.c[i]&0xff
}

func (s *state) mixAlpha(i int, new int32, k float64) {
	s.c[i] = s.c[i]&^0xff | uint32(uint8(toInt(mix(float64(uint32(new)), float64(s.c[i]&0xff), k))))
}

// faded makes a colour as much more transparent as fade says.
func faded(c uint32, fade int32) uint32 {
	if fade <= 0 {
		return c
	}
	a, f := uint64(c&0xff), uint64(fade)
	return c&^0xff | uint32(a-(a*f+0x7f)/0xff+f)&0xff
}

func fadeAt(now, t1, t2, t3, t4, a1, a2, a3 int32) int32 {
	between := func(from, to, t0, t1 int32) int32 {
		k := float64(now-t0) / float64(t1-t0)
		return toInt(float64(from)*(1-k) + float64(to)*k)
	}
	switch {
	case now < t1:
		return a1
	case now < t2:
		return between(a1, a2, t1, t2)
	case now < t3:
		return a2
	case now < t4:
		return between(a2, a3, t3, t4)
	}
	return a3
}

func tagHex(s string) int32 { return integer(strings.TrimLeft(s, "&H"), 16) }

func tagColour(s string) uint32 { return bits.ReverseBytes32(uint32(tagHex(s))) }

// Tags in the order in which their names are tried: the first that the text
// begins with is it, and the rest of the text its argument.
var tagNames = [...]struct {
	name string
	args bool // arguments only in parentheses
}{
	{"xbord", false}, {"ybord", false}, {"xshad", false}, {"yshad", false},
	{"fax", false}, {"fay", false}, {"iclip", true}, {"blur", false},
	{"fscx", false}, {"fscy", false}, {"fsc", false}, {"fsp", false},
	{"fs", false}, {"bord", false}, {"move", true}, {"frx", false},
	{"fry", false}, {"frz", false}, {"fr", false}, {"fn", false},
	{"alpha", false}, {"an", false}, {"a", false}, {"pos", true},
	{"fade", true}, {"fad", true}, {"org", true}, {"t", true},
	{"clip", true}, {"c", false}, {"1c", false}, {"2c", false},
	{"3c", false}, {"4c", false}, {"1a", false}, {"2a", false},
	{"3a", false}, {"4a", false}, {"r", false}, {"be", false}, {"b", false},
	{"i", false}, {"kt", false}, {"kf", false}, {"K", false}, {"ko", false},
	{"k", false}, {"shad", false}, {"s", false}, {"u", false},
	{"pbo", false}, {"p", false}, {"q", false}, {"fe", false},
}

type args struct {
	v [maxArgs + 1]string
	n int
}

func (a *args) push(s string) {
	if a.n <= maxArgs {
		if s = strings.TrimRight(s, " \t"); s != "" {
			a.v[a.n] = s
			a.n++
		}
	}
}

func skipSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

// tags applies the tags in s. k is how far the \t around them has got, 1
// without one, and depth how many there are.
func (s *state) tags(text string, k float64, depth int) {
	for p := 0; p < len(text); {
		i := strings.IndexByte(text[p:], '\\')
		if i < 0 {
			return
		}
		p = skipSpaces(text, p+i+1)
		q := p
		for q < len(text) && text[q] != '(' && text[q] != '\\' {
			q++
		}
		if q == p {
			continue
		}
		name := text[p:q]
		var a args
		slash := false
		if q < len(text) && text[q] == '(' {
			for q++; ; {
				q = skipSpaces(text, q)
				r := q
				for r < len(text) && text[r] != ',' && text[r] != '\\' && text[r] != ')' {
					r++
				}
				if r < len(text) && text[r] == ',' {
					a.push(text[q:r])
					q = r + 1
					continue
				}
				// A tag in here takes everything to the parenthesis, commas
				// included.
				if r < len(text) && text[r] == '\\' {
					slash = true
					for r < len(text) && text[r] != ')' {
						r++
					}
				}
				a.push(text[q:r])
				q = min(r+1, len(text))
				break
			}
		}
		p = q
		for i := range tagNames {
			t := &tagNames[i]
			if t.name[0] != name[0] || !strings.HasPrefix(name, t.name) {
				continue
			}
			if !t.args {
				a.push(name[len(t.name):])
			}
			if t.name == "t" {
				k = s.transform(&a, slash, k, depth)
			} else {
				s.tag(t.name, &a, k)
			}
			break
		}
	}
}

// transform applies \t. The tags after a \t in a \t go with the inner one,
// so it returns their k.
func (s *state) transform(a *args, slash bool, k float64, depth int) float64 {
	var t1, t2 int32
	accel := 1.0
	n := a.n - 1
	switch n {
	case 3:
		t1, t2, accel = integer(a.v[0], 10), integer(a.v[1], 10), float(a.v[2])
	case 2:
		t1, t2 = toInt(float(a.v[0])), toInt(float(a.v[1]))
	case 1:
		accel = float(a.v[0])
	}
	s.fixed = true
	if t2 == 0 {
		t2 = s.length
	}
	s.moves(int64(t1), int64(t2))
	f := 1.0
	switch {
	case s.now < t1:
		f = 0
	case s.now < t2:
		f = math.Pow(float64(s.now-t1)/float64(t2-t1), accel)
	}
	if depth > 0 {
		k = f
	}
	if n >= 0 && n <= 3 && slash && depth < maxNested {
		s.tags(a.v[n], f, depth+1)
	}
	return k
}

func (s *state) tag(name string, a *args, k float64) {
	has := a.n > 0
	arg := a.v[0]
	// value mixes a number into v. Without one v is std again.
	value := func(v *float64, std float64) {
		if has {
			*v = mix(float(arg), *v, k)
		} else {
			*v = std
		}
	}
	above := func(v *float64, std float64) {
		if value(v, std); !(*v >= 0) {
			*v = 0
		}
	}
	flag := func(std bool) bool {
		if v := integer(arg, 10); has && (v == 0 || v == 1) {
			return v == 1
		}
		return std
	}
	st := s.style
	switch name {
	case "xbord":
		above(&s.borderX, st.outline)
	case "ybord":
		above(&s.borderY, st.outline)
	case "bord":
		above(&s.borderX, st.outline)
		above(&s.borderY, st.outline)
	case "xshad":
		value(&s.shadowX, st.shadow)
	case "yshad":
		value(&s.shadowY, st.shadow)
	case "shad":
		above(&s.shadowX, st.shadow)
		above(&s.shadowY, st.shadow)
	case "fax":
		value(&s.fax, 0)
	case "fay":
		value(&s.fay, 0)
	case "blur":
		above(&s.blur, 0)
		s.blur = min(s.blur, blurMax)
	case "be":
		if has {
			s.be = min(max(toInt(mix(float(arg), float64(s.be), k)+0.5), 0), beMax)
		} else {
			s.be = 0
		}
	case "fscx", "fscy":
		v, std := &s.scaleX, st.scaleX
		if name == "fscy" {
			v, std = &s.scaleY, st.scaleY
		}
		if has {
			std = max(mix(float(arg)/100, *v, k), 0)
		}
		*v = std
	case "fsc":
		s.scaleX, s.scaleY = st.scaleX, st.scaleY
	case "fsp":
		value(&s.spacing, st.spacing)
	case "fs":
		v := 0.0
		if has {
			v = float(arg)
			if arg[0] == '+' || arg[0] == '-' {
				v = s.size * (1 + k*v/10)
			} else {
				v = mix(v, s.size, k)
			}
		}
		if !(v > 0) {
			v = st.size
		}
		s.size = v
	case "frx":
		value(&s.frx, 0)
	case "fry":
		value(&s.fry, 0)
	case "frz", "fr":
		value(&s.frz, st.angle)
	case "fn":
		s.family = st.font
		if has && arg != "0" {
			s.family = strings.TrimLeft(arg, " \t")
		}
		s.pickFont()
	case "b":
		v := integer(arg, 10)
		if !has || v != 0 && v != 1 && v < 100 {
			v = st.bold
		}
		s.bold = v
		s.pickFont()
	case "i":
		v := integer(arg, 10)
		if !has || v != 0 && v != 1 {
			v = st.italic
		}
		s.italic = v
		s.pickFont()
	case "u":
		s.underline = flag(st.underline)
	case "s":
		s.strikeout = flag(st.strikeout)
	case "fe":
		s.encoding = st.encoding
		if has {
			s.encoding = integer(arg, 10)
		}

	case "alpha":
		for i := range s.c {
			if has {
				s.mixAlpha(i, tagHex(arg), k)
			} else {
				s.mixAlpha(i, int32(st.c[i]&0xff), 1)
			}
		}
	case "1a", "2a", "3a", "4a":
		i := int(name[0] - '1')
		if has {
			s.mixAlpha(i, tagHex(arg), k)
		} else {
			s.mixAlpha(i, int32(st.c[i]&0xff), 1)
		}
	case "c", "1c", "2c", "3c", "4c":
		i := 0
		if name != "c" {
			i = int(name[0] - '1')
		}
		if has {
			s.mixColour(i, tagColour(arg), k)
		} else {
			s.mixColour(i, st.c[i], 1)
		}

	case "an", "a":
		if s.alignSet {
			break
		}
		s.alignSet = true
		v := integer(arg, 10)
		switch {
		case name == "an" && v >= 1 && v <= 9:
			s.align = numpad(v)
		case name == "a" && v >= 1 && v <= 11:
			if s.align = v; v&3 == 0 {
				s.align = 5
			}
		default:
			s.align = st.align
		}
	case "pos":
		if a.n == 2 {
			s.place(float(a.v[0]), float(a.v[1]))
		}
	case "move":
		s.move(a)
	case "org":
		if a.n == 2 && !s.hasOrigin {
			s.orgX, s.orgY = float(a.v[0]), float(a.v[1])
			s.hasOrigin, s.fixed = true, true
		}
	case "clip", "iclip":
		inverse := name == "iclip"
		if a.n == 4 {
			for i := range s.clip {
				s.clip[i] = float64(toInt(mix(float64(integer(a.v[i], 10)), s.clip[i], k)))
			}
			s.clipInverse = inverse
		} else if (a.n == 1 || a.n == 2) && !s.hasClipPath {
			s.hasClipPath, s.pathInverse = true, inverse
			s.clipPath, s.clipScale = a.v[a.n-1], 1
			if a.n == 2 {
				s.clipScale = integer(arg, 10)
			}
		}
	case "fade", "fad":
		var a1, a2, a3, t1, t2, t3, t4 int32
		switch a.n {
		case 2:
			a1, a3 = 0xff, 0xff
			t1, t2, t3, t4 = -1, integer(a.v[0], 10), integer(a.v[1], 10), -1
		case 7:
			a1, a2, a3 = integer(a.v[0], 10), integer(a.v[1], 10), integer(a.v[2], 10)
			t1, t2 = integer(a.v[3], 10), integer(a.v[4], 10)
			t3, t4 = integer(a.v[5], 10), integer(a.v[6], 10)
		default:
			return
		}
		if t1 == -1 && t4 == -1 {
			t1, t3, t4 = 0, s.length-t3, s.length
		}
		if !s.fadeSet {
			s.fade = fadeAt(s.now, t1, t2, t3, t4, a1, a2, a3)
			s.fadeSet = true
			if a1 != a2 {
				s.moves(int64(t1), int64(t2))
			}
			if a2 != a3 {
				s.moves(int64(t3), int64(t4))
			}
		}

	case "r":
		st := s.base
		if has {
			if i, ok := s.sc.byName[arg]; ok {
				st = &s.sc.styles[i]
			}
		}
		s.reset(st)
	case "kt":
		s.effectSkip, s.effectTime, s.effectReset = 0, 0, true
		if has {
			s.effectSkip = toInt(float(arg) * 10)
		}
	case "kf", "K", "ko", "k":
		switch name {
		case "k":
			s.effect = karaoke
		case "ko":
			s.effect = karaokeEdge
		default:
			s.effect = karaokeFill
		}
		v := 100.0
		if has {
			v = float(arg)
		}
		s.effectSkip += s.effectTime
		s.effectTime = toInt(v * 10)
	case "p":
		s.drawing = max(integer(arg, 10), 0)
	case "pbo":
		s.pbo = float(arg)
	case "q":
		v := integer(arg, 10)
		if !has || v < 0 || v > 3 {
			v = s.sc.wrap
		}
		s.wrap = v
	}
}

func (s *state) place(x, y float64) {
	if !s.positioned {
		s.posX, s.posY = x, y
		s.positioned, s.fixed = true, true
	}
}

func (s *state) move(a *args) {
	if a.n != 4 && a.n != 6 || s.positioned {
		return
	}
	x1, y1, x2, y2 := float(a.v[0]), float(a.v[1]), float(a.v[2]), float(a.v[3])
	var t1, t2 int32
	if a.n == 6 {
		t1, t2 = integer(a.v[4], 10), integer(a.v[5], 10)
		t1, t2 = min(t1, t2), max(t1, t2)
	}
	if t1 <= 0 && t2 <= 0 {
		t1, t2 = 0, s.length
	}
	k := 1.0
	switch {
	case s.now <= t1:
		k = 0
	case s.now < t2:
		k = float64(s.now-t1) / (float64(t2) - float64(t1))
	}
	s.place(k*(x2-x1)+x1, k*(y2-y1)+y1)
	if x1 != x2 || y1 != y2 {
		s.moves(int64(t1), int64(t2))
	}
}

// moves says that the event changes from t1 to t2.
func (s *state) moves(t1, t2 int64) {
	switch now := int64(s.now); {
	case now < t1:
		s.next = min(s.next, t1)
	case now < t2:
		s.next = now
	}
}

// scrolling reads the effect of an event.
func (s *state) scrolling(e string, v View) {
	if e == "" {
		return
	}
	var n [4]int32
	cnt := 0
	for _, f := range strings.SplitN(e, ";", 6)[1:] {
		if cnt < len(n) {
			n[cnt] = integer(f, 10)
			cnt++
		}
	}
	lx, ly := s.sc.layoutRes(v)
	shift := func(delay int32, scale float64) float64 {
		return float64(s.now) / (math.Trunc(max(float64(delay)/scale, 1)) * scale)
	}
	switch {
	case strings.HasPrefix(e, "Banner;"):
		if cnt < 1 {
			return
		}
		s.scroll = scrollLeft
		if cnt >= 2 && n[1] != 0 {
			s.scroll = scrollRight
		}
		s.scrollShift = shift(n[0], lx/s.sc.resX)
		s.wrap = 2
	case strings.HasPrefix(e, "Scroll up;"), strings.HasPrefix(e, "Scroll down;"):
		if cnt < 3 {
			return
		}
		s.scroll = scrollUp
		if e[7] == 'd' {
			s.scroll = scrollDown
		}
		s.scrollShift = shift(n[2], ly/s.sc.resY)
		s.scrollY0, s.scrollY1 = float64(min(n[0], n[1])), float64(max(n[0], n[1]))
	default:
		return
	}
	s.fixed, s.next = true, int64(s.now)
}

// placed reports whether an event has tags that only make sense where its
// author put it, so that the viewer's text size doesn't apply.
func placed(text string) bool {
	for {
		i := strings.IndexByte(text, '{')
		if i < 0 {
			return false
		}
		if i > 0 && text[i-1] == '\\' && !escapedBackslash(text[:i-1]) {
			text = text[i+1:]
			continue
		}
		text = text[i+1:]
		end := strings.IndexByte(text, '}')
		if end < 0 {
			end = len(text)
		}
		for t := text[:end]; ; {
			j := strings.IndexByte(t, '\\')
			if j < 0 {
				break
			}
			t = t[j+1:]
			for _, name := range [...]string{"p", "move", "clip", "iclip", "org"} {
				if strings.HasPrefix(t, name) {
					return true
				}
			}
		}
		text = text[end:]
	}
}

// escapedBackslash reports whether the backslash after s belongs to one
// before it.
func escapedBackslash(s string) bool {
	n := len(s) - len(strings.TrimRight(s, "\\"))
	return n&1 != 0
}
