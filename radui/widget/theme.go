package widget

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// Scheme selects light or dark colors.
type Scheme uint8

// Scheme values.
const (
	Light Scheme = iota
	Dark
)

// Palette holds a theme's colors.
type Palette struct {
	Window        gfx.Color // window background
	Surface       gfx.Color // raised panels: menus, dialogs, cards
	Field         gfx.Color // text field and list backgrounds
	Control       gfx.Color // button face
	ControlHover  gfx.Color
	ControlPress  gfx.Color
	Text          gfx.Color
	TextMuted     gfx.Color // secondary text, placeholders
	TextDisabled  gfx.Color
	Border        gfx.Color
	BorderStrong  gfx.Color // field borders, slider tracks
	Accent        gfx.Color // default buttons, checked boxes, focus rings
	AccentHover   gfx.Color
	AccentText    gfx.Color // text on Accent
	Selection     gfx.Color // selected text and list rows
	SelectionText gfx.Color
	// SelectionInactive is selected text in a widget without focus (say,
	// a find match selected while the find field has focus). Zero means
	// Selection faded towards Field.
	SelectionInactive gfx.Color
	// Highlight marks text found by a search, behind the normal text
	// colour (see MatchStyler). Zero means a yellow suited to Scheme.
	Highlight   gfx.Color
	Hover       gfx.Color // translucent overlay for hovered rows and items
	Danger      gfx.Color // errors, destructive actions
	Warning     gfx.Color
	Success     gfx.Color
	Shadow      gfx.Color
	Scrim       gfx.Color // behind modal dialogs
	TooltipBg   gfx.Color
	TooltipText gfx.Color
}

// LightPalette and DarkPalette are the built-in colors, and the base
// Tokens derive palettes from. Treat them as read-only: to change
// colours, use Theme.WithTokens or copy a theme and set its Palette.
var (
	LightPalette = Palette{
		Window: gfx.RGB(246, 246, 247), Surface: gfx.RGB(255, 255, 255), Field: gfx.RGB(255, 255, 255),
		Control: gfx.RGB(252, 252, 252), ControlHover: gfx.RGB(240, 241, 243), ControlPress: gfx.RGB(226, 228, 232),
		Text: gfx.RGB(28, 30, 33), TextMuted: gfx.RGB(104, 110, 118), TextDisabled: gfx.RGB(160, 164, 170),
		Border: gfx.RGB(222, 224, 228), BorderStrong: gfx.RGB(186, 190, 197),
		Accent: gfx.RGB(38, 112, 222), AccentHover: gfx.RGB(28, 98, 204), AccentText: gfx.RGB(255, 255, 255),
		Selection: gfx.RGB(193, 216, 250), SelectionText: gfx.RGB(28, 30, 33),
		Highlight: gfx.RGB(255, 224, 120),
		Hover:     gfx.RGBA(0, 0, 0, 14), Danger: gfx.RGB(204, 46, 46),
		Warning: gfx.RGB(176, 110, 0), Success: gfx.RGB(30, 135, 70),
		Shadow: gfx.RGBA(0, 0, 0, 60), Scrim: gfx.RGBA(0, 0, 0, 90),
		TooltipBg: gfx.RGB(48, 50, 54), TooltipText: gfx.RGB(240, 240, 240),
	}
	DarkPalette = Palette{
		Window: gfx.RGB(32, 33, 36), Surface: gfx.RGB(44, 45, 49), Field: gfx.RGB(24, 25, 27),
		Control: gfx.RGB(52, 54, 58), ControlHover: gfx.RGB(62, 64, 69), ControlPress: gfx.RGB(74, 76, 82),
		Text: gfx.RGB(232, 233, 235), TextMuted: gfx.RGB(156, 160, 167), TextDisabled: gfx.RGB(102, 106, 112),
		Border: gfx.RGB(60, 62, 67), BorderStrong: gfx.RGB(88, 91, 97),
		Accent: gfx.RGB(76, 146, 245), AccentHover: gfx.RGB(98, 160, 248), AccentText: gfx.RGB(255, 255, 255),
		Selection: gfx.RGB(38, 79, 138), SelectionText: gfx.RGB(240, 242, 245),
		SelectionInactive: gfx.RGB(70, 76, 88), Highlight: gfx.RGB(130, 96, 24),
		Hover: gfx.RGBA(255, 255, 255, 16), Danger: gfx.RGB(240, 90, 90),
		Warning: gfx.RGB(240, 175, 60), Success: gfx.RGB(90, 200, 125),
		Shadow: gfx.RGBA(0, 0, 0, 110), Scrim: gfx.RGBA(0, 0, 0, 120),
		TooltipBg: gfx.RGB(230, 231, 233), TooltipText: gfx.RGB(28, 30, 33),
	}
)

// Theme is the look shared by a Root's widgets: colors, fonts and
// metrics. Change it with Root.SetTheme, which repaints everything, or
// give part of the tree its own with Base.SetTheme or SetThemeFunc.
// Make one with NewTheme or NewThemeFonts (the zero Theme has no fonts)
// and restyle it with WithTokens.
//
// A Theme may be copied by value to change fields; the copy shares the
// fonts and their face cache:
//
//	big := *root.Theme()
//	big.FontSize = 20
//	heading.SetTheme(&big)
//
// Do not modify a theme that is in use; make a copy and set it.
type Theme struct {
	// Scheme is light or dark; the Palette holds the colours. The
	// metrics below are in logical pixels.
	Scheme Scheme
	Palette
	FontSize      float64 // body text, logical pixels
	Radius        float64 // control corner radius
	ControlHeight float64 // buttons, fields, rows
	Spacing       float64 // default gap between widgets
	Padding       float64 // inner padding of controls
	BorderWidth   float64
	FocusWidth    float64 // focus ring
	// Type is the type scale: the size and style of each kind of text,
	// such as Type[TypeTitle]. Theme.Font(role) gives the face.
	Type TypeScale
	// ScrimBlur, if positive, blurs the window behind modal dialogs, as
	// a Gaussian of this standard deviation in logical pixels, under the
	// scrim colour. The blurred backdrop is cached while the dialog is
	// open and redone when something behind it changes.
	ScrimBlur float64
	// NoTextGamma and NoStemDarkening switch off the text renderer's
	// gamma-correct coverage and stem darkening (text.Renderer's NoGamma
	// and NoStemDarkening), for apps that need the exact pixels of radui
	// 0.2. Set both for that. With neither set, the system decides which
	// text gets which (see "Text rendering" in package text).
	NoTextGamma, NoStemDarkening bool
	// NoTextHinting and NoSubpixelText switch off fitting letters to the
	// screen's pixels, which windows do on Linux and the BSDs where the
	// desktop's settings ask for it, and on Windows: hinting (text.Renderer.Hinting)
	// keeps the tops and bottoms of letters on whole pixels, and subpixel
	// antialiasing (text.Renderer.Subpixel) uses the red, green and blue
	// stripes of the screen's pixels, on Windows where ClearType is on. Set NoSubpixelText in an app that
	// draws text into surfaces of its own while painting and then scales
	// or saves them. Screenshots, printing and export never have subpixel
	// text.
	NoTextHinting, NoSubpixelText bool

	tokens              Tokens
	regular, bold, mono []*text.Font
	italic, boldItalic  []*text.Font // nil: use regular and bold
	faces               map[faceKey]*text.Face
}

type faceKey struct {
	size  float64
	style FontStyle
}

// FontStyle picks one of the theme's font families.
type FontStyle uint8

// FontStyle values.
const (
	Regular FontStyle = iota
	Bold
	Mono
	// Italic and BoldItalic are the regular and bold families' italics. A
	// NewTheme slants the upright letters where the system's family has
	// none (text.Font.SyntheticSlant); a theme of NewThemeFonts, which is
	// given no italic fonts, draws them upright.
	Italic
	BoldItalic
)

// NewTheme loads the system UI fonts (regular, bold and monospace) and
// returns a theme with the given colors. Loading scans the font
// directories, so make one theme and share it between Roots; switch
// schemes with WithScheme, which keeps the fonts. s is the theme's
// scheme; a Root following the desktop (Root.FollowSystem, on by
// default) replaces it whenever the desktop states a preference.
//
// The error is text.Catalog.UI's: no regular UI font could be found or
// parsed. A missing bold, italic or monospace font is not an error; the
// theme uses the regular one instead.
func NewTheme(s Scheme) (*Theme, error) {
	cat := text.ScanFonts()
	reg, err := cat.UI(400)
	if err != nil {
		return nil, err
	}
	bold, err := cat.UI(700)
	if err != nil {
		bold = reg
	}
	mono, err := cat.Monospace(400)
	if err != nil {
		mono = reg
	}
	t := NewThemeFonts(s, reg, bold, mono)
	t.italic, _ = cat.UIItalic(400)
	t.boldItalic, _ = cat.UIItalic(700)
	return t, nil
}

// MustTheme is NewTheme for the built-in Light and Dark schemes, for
// apps that cannot run without their UI font anyway: it returns the
// theme and panics with NewTheme's error when no UI font could be found
// or parsed. Use NewTheme to handle that error (for example, to fall back
// to fonts of the app's own with NewThemeFonts).
func MustTheme(s Scheme) *Theme {
	return mustTheme(NewTheme(s))
}

func mustTheme(t *Theme, err error) *Theme {
	if err != nil {
		panic(err)
	}
	return t
}

// NewThemeFonts returns a theme using the given font fallback lists.
// bold and mono may be nil to reuse regular.
func NewThemeFonts(s Scheme, regular, bold, mono []*text.Font) *Theme {
	if bold == nil {
		bold = regular
	}
	if mono == nil {
		mono = regular
	}
	t := &Theme{Scheme: s, regular: regular, bold: bold, mono: mono, faces: map[faceKey]*text.Face{}}
	t.applyTokens(Tokens{})
	return t
}

func (t *Theme) setScheme(s Scheme) {
	t.Scheme = s
	t.Palette = t.tokens.Palette(s)
}

// WithScheme returns a copy of t with the other scheme's palette, made
// from the theme's Tokens, sharing fonts and metrics. Palette colours set
// by hand are not carried over; restyle with WithTokens to keep them
// across schemes.
func (t *Theme) WithScheme(s Scheme) *Theme {
	c := *t
	c.faces = t.faces
	c.setScheme(s)
	return &c
}

// Face returns a face of the given style at size logical pixels; size 0
// means FontSize.
func (t *Theme) Face(style FontStyle, size float64) *text.Face {
	if size <= 0 {
		size = t.FontSize
	}
	k := faceKey{size, style}
	if f := t.faces[k]; f != nil {
		return f
	}
	fonts := t.regular
	switch style {
	case Bold:
		fonts = t.bold
	case Mono:
		fonts = t.mono
	case Italic:
		if t.italic != nil {
			fonts = t.italic
		}
	case BoldItalic:
		fonts = t.bold
		if t.boldItalic != nil {
			fonts = t.boldItalic
		}
	}
	f := text.NewFace(size, fonts...)
	t.faces[k] = f
	return f
}

// WithFonts returns a copy of t whose style uses fonts (a font and its
// fallbacks, as from text.ScanFonts), such as a serif family for Regular
// or another monospace font. The copy has its own face cache.
func (t *Theme) WithFonts(style FontStyle, fonts []*text.Font) *Theme {
	n := *t
	n.faces = map[faceKey]*text.Face{}
	switch style {
	case Regular:
		n.regular = fonts
	case Bold:
		n.bold = fonts
	case Mono:
		n.mono = fonts
	case Italic:
		n.italic = fonts
	case BoldItalic:
		n.boldItalic = fonts
	}
	return &n
}

// zoomed returns a copy of t whose text is z times as large, with faces
// of its own, which go when it does.
func (t *Theme) zoomed(z float64) *Theme {
	n := *t
	n.FontSize *= z
	n.faces = map[faceKey]*text.Face{}
	return &n
}

// Body returns the regular face at FontSize.
func (t *Theme) Body() *text.Face { return t.Face(Regular, 0) }

// withSchemeAccent returns a copy of t in scheme s with accent token
// acc (zero for the default).
func (t *Theme) withSchemeAccent(s Scheme, acc gfx.Color) *Theme {
	n := *t
	n.faces = t.faces
	n.tokens.Accent = acc
	n.setScheme(s)
	return &n
}

// WithAccent returns a copy of t whose accent, accent hover, text on
// accent and selection colours derive from c. It sets Tokens.Accent, so
// WithScheme keeps the accent; other colours are left as they are.
func (t *Theme) WithAccent(c gfx.Color) *Theme {
	n := *t
	n.faces = t.faces
	c.A = 255
	n.tokens.Accent = c
	accentColors(&n.Palette, c, n.Scheme)
	return &n
}
