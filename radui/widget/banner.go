package widget

import (
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/internal/icons"
	"git.radon.win/radon/radgo/radui/window"
)

// BannerKind selects a banner's colour and icon.
type BannerKind uint8

// BannerKind values.
const (
	// BannerInfo is a neutral message ("You are offline"), in the
	// theme's Accent colour.
	BannerInfo BannerKind = iota
	// BannerWarning needs attention ("This file changed on disk"), in
	// the theme's Warning colour.
	BannerWarning
	// BannerError says something failed ("Sync failed"), in the theme's
	// Danger colour.
	BannerError
)

// String returns "info", "warning" or "error".
func (k BannerKind) String() string {
	switch k {
	case BannerWarning:
		return "warning"
	case BannerError:
		return "error"
	}
	return "info"
}

var (
	bannerInfoIcon    = fromIcons(icons.Info)
	bannerWarningIcon = fromIcons(icons.Warning)
	bannerErrorIcon   = fromIcons(icons.Error)
)

// Banner is a message bar inside a pane, such as "This file changed on
// disk" with a Reload button: an icon, the text, up to a few action
// buttons and a close button, tinted by its kind (info, warning or
// error). Unlike a Toast it is part of the layout and stays until it is
// closed; unlike a Dialog it blocks nothing. Put it above the pane's
// content, in a Column:
//
//	b := widget.NewBanner(widget.BannerWarning, "This file changed on disk.")
//	b.AddAction("Reload", reload)
//	pane := widget.Column(b, widget.Grow(editor, 1))
//
// The close button and Close hide the banner (Base.SetHidden), so the
// content below moves up, and then call OnClose. SetHidden(false) shows
// it again. Action buttons do not close it: call Close in their
// callback when they should.
//
// Keyboard: the action and close buttons are Tab stops; Escape while one
// of them has the focus closes a closable banner. In a right-to-left
// layout the row is mirrored (icon and coloured edge on the right,
// close button on the left); the icons are not flipped.
//
// Screen readers see the banner as an alert named by its text and
// described by its kind, with its buttons inside. They announce it when
// it appears (when it is added to a window or shown again), and on macOS
// also when its text changes; on Linux a new text while it stays shown
// is not announced again. These announcements have not been checked
// with Orca or VoiceOver on a real desktop.
//
// Banner embeds Flex for its layout. Its children are its own: use
// AddAction rather than Add or SetChildren. Flex.Padding, Gap and
// Radius may be changed; Flex.Background, if set, replaces the tint.
// Make one with NewBanner; the zero Banner is not usable.
type Banner struct {
	Flex
	// OnClose is called after the banner is closed by its close button,
	// Escape or Close.
	OnClose func()

	kind     BannerKind
	icon     *IconView
	msg      *Label
	actions  []*Button
	closeBtn *Button
	noClose  bool
}

// NewBanner returns a closable banner of kind k showing text.
func NewBanner(k BannerKind, text string) *Banner {
	b := &Banner{kind: k}
	b.Axis, b.Align, b.Gap = Horizontal, AlignCenter, 8
	b.Padding = Insets{Top: 6, Right: 6, Bottom: 6, Left: 12}
	b.icon = NewIconView(nil, 18)
	b.msg = NewLabel(text)
	b.msg.Wrap = true
	b.msg.Grow, b.msg.Shrink = 1, 1
	b.closeBtn = NewIconButton(closeIcon, englishStrings.Close, b.Close)
	b.closeBtn.Tooltip = ""
	// Hover and press shades that show on the tint.
	b.closeBtn.SetThemeFunc(func(th *Theme) *Theme {
		n := *th
		n.ControlHover = th.Text.WithAlpha(24)
		n.ControlPress = th.Text.WithAlpha(44)
		return &n
	})
	b.setKind(k)
	b.rebuild()
	return b
}

// Kind returns the banner's kind.
func (b *Banner) Kind() BannerKind { return b.kind }

// SetKind changes the banner's kind, so its colour and icon.
func (b *Banner) SetKind(k BannerKind) {
	if k != b.kind {
		b.setKind(k)
		b.Invalidate()
	}
}

func (b *Banner) setKind(k BannerKind) {
	b.kind = k
	ic := bannerInfoIcon
	switch k {
	case BannerWarning:
		ic = bannerWarningIcon
	case BannerError:
		ic = bannerErrorIcon
	}
	// The icon is drawn in the kind's colour of the theme it is painted
	// with.
	b.icon.Icon = func(p *Painter, r gfx.Rect, _ gfx.Color) { ic(p, r, b.color(p.Theme)) }
	b.icon.Invalidate()
}

// Text returns the message.
func (b *Banner) Text() string { return b.msg.Text() }

// SetText changes the message.
func (b *Banner) SetText(s string) { b.msg.SetText(s) }

// AddAction adds a button labelled label that calls onClick, after the
// text and any earlier actions, and returns it (to change its Kind,
// say, or disable it). Clicking it does not close the banner.
func (b *Banner) AddAction(label string, onClick func()) *Button {
	bt := NewButton(label, onClick)
	b.actions = append(b.actions, bt)
	b.rebuild()
	return bt
}

// ClearActions removes the action buttons.
func (b *Banner) ClearActions() {
	if len(b.actions) > 0 {
		b.actions = nil
		b.rebuild()
	}
}

// Closable reports whether the banner has a close button.
func (b *Banner) Closable() bool { return !b.noClose }

// SetClosable shows or hides the close button (shown by default). A
// banner without one goes away only when the app closes or hides it,
// such as "Merge in progress" until the merge ends.
func (b *Banner) SetClosable(on bool) {
	if on == b.noClose {
		b.noClose = !on
		b.closeBtn.SetHidden(!on)
	}
}

// Close hides the banner and calls OnClose. It does nothing while the
// banner is hidden.
func (b *Banner) Close() {
	if b.Hidden() {
		return
	}
	b.SetHidden(true)
	if b.OnClose != nil {
		b.OnClose()
	}
}

func (b *Banner) rebuild() {
	kids := []Widget{b.icon, b.msg}
	for _, a := range b.actions {
		kids = append(kids, a)
	}
	kids = append(kids, b.closeBtn)
	b.Flex.SetChildren(kids...)
}

// color returns the kind's colour in theme t.
func (b *Banner) color(t *Theme) gfx.Color {
	switch b.kind {
	case BannerWarning:
		return t.Warning
	case BannerError:
		return t.Danger
	}
	return t.Accent
}

// bannerTint is how far the background goes from the window colour
// towards the kind's colour.
const bannerTint = 0.14

// bannerEdge is the width of the coloured edge at the start side, in
// logical pixels.
const bannerEdge = 3

// Paint draws the tinted background and the coloured edge on the start
// side (the left, or the right in a right-to-left layout).
func (b *Banner) Paint(p *Painter) {
	t := p.Theme
	c := b.color(t).WithAlpha(255)
	r := b.Bounds()
	bg := b.Background
	if bg.A == 0 {
		bg = Mix(t.Window, c, bannerTint)
	}
	// The edge is the kind's colour showing past the background, which
	// is inset on the start side: with a Radius it follows the corners.
	in := gfx.Rect{X: r.X + bannerEdge, Y: r.Y, W: max(0, r.W-bannerEdge), H: r.H}
	if b.rtl() {
		in.X = r.X
	}
	p.FillRound(r, b.Radius, c)
	p.FillRound(in, b.Radius, bg)
	b.paintBorder(p)
}

// Event closes a closable banner on Escape while one of its buttons has
// the focus.
func (b *Banner) Event(e Event) bool {
	k, ok := e.(*KeyEvent)
	if !ok || !k.Pressed || k.Key != window.KeyEscape || b.noClose ||
		k.Mods&^(window.ModCapsLock|window.ModNumLock) != 0 {
		return false
	}
	b.Close()
	return true
}

// Access describes the banner as an alert named by its text and
// described by its kind.
func (b *Banner) Access(ac *AccessContext) {
	ac.Node.Role = a11y.RoleAlert
	ac.Node.Name = b.msg.Text()
	str := stringsOf(b)
	switch b.kind {
	case BannerWarning:
		ac.Node.Description = str.BannerWarning
	case BannerError:
		ac.Node.Description = str.BannerError
	default:
		ac.Node.Description = str.BannerInformation
	}
}

// stringsChanged names the close button from the Root's Strings.
func (b *Banner) stringsChanged() { b.closeBtn.Label = stringsOf(b).Close }
