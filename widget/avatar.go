package widget

import (
	"hash/fnv"
	"image"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/unicode/segment"
	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
)

// AvatarStatus is the presence an Avatar's status dot shows.
type AvatarStatus uint8

const (
	AvatarNoStatus AvatarStatus = iota // no dot
	AvatarOnline                       // the Success colour
	AvatarAway                         // the Warning colour
	AvatarBusy                         // the Danger colour
	AvatarOffline                      // grey
)

// DefaultAvatarSize is an Avatar's diameter, in logical pixels, when its
// Size is 0.
const DefaultAvatarSize = 32

// Avatar is a round picture of a person or account, for chat and
// account lists: the person's image when it has one, else their
// initials on a colour picked from their name, so the same name always
// gets the same colour. An optional status dot at the bottom end corner
// shows presence (online, away, busy, offline). An avatar takes no input
// and no focus.
//
// The image is scaled down once to the size it is shown at (and again
// when that size or the window's scale changes) and cropped to a
// circle, centred, filling it. SetImage takes an already decoded image:
// decode and size limits are the caller's, as for Image.
//
// The circle keeps its size, centred, when its container stretches it,
// and shrinks to fit a smaller rectangle. In a right-to-left layout the
// status dot sits at the bottom left.
//
// Assistive technologies see an image named by Base.Label or, if that
// is empty, by the name, described by the status ("Online").
//
// The zero Avatar is usable: an empty circle of DefaultAvatarSize until
// SetName or SetImage gives it something to show.
//
// Experimental: new in 2.1 and tested only in the package's tests
// (offscreen, with the test fonts), not yet with a screen reader or in
// an application on a desktop; its look may still change. Loading the
// image in the background is #227's async Image, not part of Avatar.
type Avatar struct {
	Base
	// Size is the diameter in logical pixels; 0 or less means
	// DefaultAvatarSize. Call Relayout after changing it.
	Size float64
	// Status picks the status dot; the zero value shows none. Call
	// Invalidate after changing it.
	Status AvatarStatus

	name     string
	initials string
	src      *gfx.Surface
	scaled   *gfx.Surface // src resized to cover scaledPx device pixels
	scaledPx int
	lay      *text.Layout
	laySize  float64
}

// NewAvatar returns an avatar showing the initials of name.
func NewAvatar(name string) *Avatar {
	a := &Avatar{}
	a.SetName(name)
	return a
}

// Name returns the avatar's name.
func (a *Avatar) Name() string { return a.name }

// SetName changes the name, which gives the initials, the colour behind
// them and the accessible name.
func (a *Avatar) SetName(name string) {
	if name == a.name {
		return
	}
	a.name, a.initials, a.lay = name, Initials(name), nil
	a.Invalidate()
	a.accessChanged()
}

// SetImage shows img instead of the initials; nil goes back to the
// initials. A *gfx.Surface is used as it is, without a copy (do not
// change it while the avatar shows it); other images are converted
// once.
func (a *Avatar) SetImage(img image.Image) {
	switch v := img.(type) {
	case nil:
		a.src = nil
	case *gfx.Surface:
		a.src = v
	default:
		a.src = gfx.FromImage(v)
	}
	if a.src != nil && (a.src.W <= 0 || a.src.H <= 0) {
		a.src = nil
	}
	a.scaled, a.scaledPx = nil, 0
	a.Invalidate()
}

// HasImage reports whether the avatar shows an image.
func (a *Avatar) HasImage() bool { return a.src != nil }

// Initials returns the initials an Avatar shows for name: the first
// letter of its first word and of its last, in upper case ("Ada
// Lovelace" gives "AL", "ada" gives "A", "Jean-Luc Picard" gives "JP").
// Leading punctuation of a word is skipped, so "(Ada) Lovelace" and
// "@ada" work. A first letter is a whole character as the user sees it
// (a grapheme cluster), so accents stay whole; an absurdly long cluster
// is cut to its first code point. A name with no
// letters or digits gives "".
func Initials(name string) string {
	var words []string
	for _, w := range strings.Fields(name) {
		w = strings.TrimLeftFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if w != "" {
			words = append(words, w)
		}
	}
	first := func(w string) string {
		n := segment.FirstGrapheme(w)
		if n > maxInitialBytes {
			// A run of combining marks: keep the base character.
			_, n = utf8.DecodeRuneInString(w)
		}
		return strings.ToUpper(w[:n])
	}
	switch len(words) {
	case 0:
		return ""
	case 1:
		return first(words[0])
	}
	return first(words[0]) + first(words[len(words)-1])
}

// maxInitialBytes bounds one initial: a longer grapheme cluster (a
// letter with hundreds of combining marks) is cut to its first
// character.
const maxInitialBytes = 32

// avatarPalette holds the colours behind initials: mid tones that read
// on light and dark themes, each with white or black text by textOn.
var avatarPalette = [...]gfx.Color{
	gfx.RGB(0xd3, 0x4b, 0x4b), // red
	gfx.RGB(0xd9, 0x7a, 0x2b), // orange
	gfx.RGB(0xb8, 0x9a, 0x1f), // ochre
	gfx.RGB(0x4f, 0xa3, 0x4f), // green
	gfx.RGB(0x2f, 0x9c, 0x95), // teal
	gfx.RGB(0x3b, 0x7d, 0xd8), // blue
	gfx.RGB(0x7a, 0x5c, 0xd6), // violet
	gfx.RGB(0xc2, 0x4f, 0x9a), // pink
}

// avatarColor returns the colour behind the initials of name.
func avatarColor(name string) gfx.Color {
	h := fnv.New32a()
	h.Write([]byte(name))
	return avatarPalette[h.Sum32()%uint32(len(avatarPalette))]
}

func (a *Avatar) diameter() float64 {
	if a.Size > 0 {
		return a.Size
	}
	return DefaultAvatarSize
}

// Measure returns a square of the avatar's diameter.
func (a *Avatar) Measure(c Constraints) Size {
	d := a.diameter()
	return c.Clamp(Size{d, d})
}

// circle is where the avatar is drawn: a square of its diameter, or
// less in a smaller rectangle, centred.
func (a *Avatar) circle() gfx.Rect {
	d := min(a.diameter(), a.rect.W, a.rect.H)
	return gfx.Rect{X: (a.rect.W - d) / 2, Y: (a.rect.H - d) / 2, W: d, H: d}
}

// dotRect is the status dot's square, its ring included.
func (a *Avatar) dotRect() gfx.Rect {
	c := a.circle()
	s := math.Round(max(8, c.W*0.3))
	// On the circle's edge at 45 degrees below the end side.
	k := c.W / 2 * (1 - math.Sqrt2/2)
	r := gfx.Rect{X: c.X + c.W - k - s/2 - 1, Y: c.Y + c.H - k - s/2 - 1, W: s, H: s}
	r.X = min(r.X, c.X+c.W-s)
	r.Y = min(r.Y, c.Y+c.H-s)
	if a.rtl() {
		r = mirrorX(r, a.rect.W)
	}
	return r
}

// ThemeChanged drops the cached text layout.
func (a *Avatar) ThemeChanged() { a.lay = nil }

// fitted returns the image resized to cover px by px device pixels.
func (a *Avatar) fitted(px int) *gfx.Surface {
	if a.scaled != nil && a.scaledPx == px {
		return a.scaled
	}
	sw, sh := float64(a.src.W), float64(a.src.H)
	k := float64(px) / min(sw, sh)
	if k >= 1 {
		// Enlarging: the paint's bilinear sampling does that.
		a.scaled, a.scaledPx = a.src, px
		return a.src
	}
	w, h := max(1, int(math.Round(sw*k))), max(1, int(math.Round(sh*k)))
	a.scaled, a.scaledPx = gfx.Resize(a.src, w, h, gfx.ResampleArea), px
	return a.scaled
}

// Paint draws the image or the initials, then the status dot.
func (a *Avatar) Paint(p *Painter) {
	c := a.circle()
	if c.Empty() {
		return
	}
	t := p.Theme
	scale := p.Scale
	if scale <= 0 {
		scale = 1
	}
	switch {
	case a.src != nil:
		px := max(1, int(math.Ceil(c.W*scale)))
		img := a.fitted(px)
		// Cover the circle: the image's shorter side spans it.
		k := c.W / min(float64(img.W), float64(img.H))
		w, h := float64(img.W)*k, float64(img.H)*k
		xf := gfx.Scale(k, k).Then(gfx.Translate(c.X+(c.W-w)/2, c.Y+(c.H-h)/2))
		p.FillRoundPaint(c, c.W/2, gfx.Pattern{Image: img, Transform: xf})
	default:
		bg := avatarColor(a.name)
		if a.name == "" {
			bg = Mix(t.Text, t.Window, 0.8)
		}
		p.FillRound(c, c.W/2, bg)
		if a.initials != "" {
			size := math.Round(c.W * 0.4)
			if a.lay == nil || a.laySize != size {
				a.lay = t.Face(Bold, size).Layout(a.initials, text.Options{})
				a.laySize = size
			}
			l := a.lay
			p.DrawLayout(l, c.X+(c.W-l.Width)/2, c.Y+(c.H-l.Height)/2, textOn(bg))
		}
	}
	if col, ok := a.statusColor(t); ok {
		r := a.dotRect()
		p.FillRound(r, r.W/2, t.Window)
		r = r.Inset(2)
		p.FillRound(r, r.W/2, col)
	}
}

// statusColor returns the status dot's colour, and false for no dot.
func (a *Avatar) statusColor(t *Theme) (gfx.Color, bool) {
	switch a.Status {
	case AvatarOnline:
		return t.Success, true
	case AvatarAway:
		return t.Warning, true
	case AvatarBusy:
		return t.Danger, true
	case AvatarOffline:
		return Mix(t.Text, t.Window, 0.55), true
	}
	return gfx.Color{}, false
}

// Access describes the avatar as an image named by the name and
// described by the status (Accessible).
func (a *Avatar) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleImage
	c.Node.Name = a.name
	st := stringsOf(a)
	switch a.Status {
	case AvatarOnline:
		c.Node.Description = st.StatusOnline
	case AvatarAway:
		c.Node.Description = st.StatusAway
	case AvatarBusy:
		c.Node.Description = st.StatusBusy
	case AvatarOffline:
		c.Node.Description = st.StatusOffline
	}
}
