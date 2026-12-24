//go:build linux

package window

import (
	"image"
	"image/draw"
	"math"

	"git.radon.win/radon/radgo/radlib/image/xcursor"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Theme cursors on Wayland (#283), for compositors without
// cursor-shape-v1: the shapes come from the user's XCursor theme
// (XCURSOR_THEME, XCURSOR_SIZE and XCURSOR_PATH), at the window's scale
// rounded up to a whole number, on a cursor surface of their own. An
// animated cursor shows its first picture only.
//
// Each shape is read from disk the first time it is shown at a scale,
// also when the theme turns out not to have it, and kept until the App
// closes: at most one picture for each shape and scale. A picture's
// buffer is written once and destroyed only at close, so the compositor
// may hold it as long as it likes. Tablet tools get no theme cursor, as
// they got no arrow before.

// maxThemeScale bounds the scale a theme cursor is loaded for.
const maxThemeScale = 8

type wlThemeState struct {
	theme  *xcursor.Theme // nil until a cursor is first needed
	size   int            // the user's cursor size, in logical pixels
	surf   *wayland.Surface
	images map[wlThemeKey]*wlCustomCursor // nil: the theme has none
}

type wlThemeKey struct {
	c     Cursor
	scale int
}

// themeAliases are the names themes gave each shape before they took the
// CSS ones (X11's cursor font, Qt and GTK).
var themeAliases = [...][]string{
	CursorDefault:    {"left_ptr", "arrow"},
	CursorText:       {"xterm", "ibeam"},
	CursorPointer:    {"hand2", "pointing_hand"},
	CursorCrosshair:  {"cross"},
	CursorMove:       {"fleur"},
	CursorWait:       {"watch"},
	CursorNotAllowed: {"crossed_circle", "forbidden"},
	CursorResizeEW:   {"sb_h_double_arrow", "size_hor", "h_double_arrow"},
	CursorResizeNS:   {"sb_v_double_arrow", "size_ver", "v_double_arrow"},
	CursorResizeNESW: {"fd_double_arrow", "size_bdiag"},
	CursorResizeNWSE: {"bd_double_arrow", "size_fdiag"},
	CursorHelp:       {"question_arrow", "whats_this", "left_ptr_help"},
	CursorProgress:   {"left_ptr_watch", "half-busy"},
	CursorCell:       {"plus"},
	CursorAlias:      {"dnd-link", "link"},
	CursorCopy:       {"dnd-copy"},
	CursorNoDrop:     {"dnd-no-drop"},
	CursorGrab:       {"openhand", "hand1"},
	CursorGrabbing:   {"closedhand"},
	CursorAllScroll:  {"fleur"},
	CursorResizeCol:  {"split_h", "sb_h_double_arrow"},
	CursorResizeRow:  {"split_v", "sb_v_double_arrow"},
	CursorResizeN:    {"top_side"},
	CursorResizeE:    {"right_side"},
	CursorResizeS:    {"bottom_side"},
	CursorResizeW:    {"left_side"},
	CursorResizeNE:   {"top_right_corner"},
	CursorResizeNW:   {"top_left_corner"},
	CursorResizeSE:   {"bottom_right_corner"},
	CursorResizeSW:   {"bottom_left_corner"},
}

// themeNames are the file names to look for, the CSS name first.
func themeNames(c Cursor) []string {
	names := []string{cursorTable[c].css}
	if int(c) < len(themeAliases) {
		names = append(names, themeAliases[c]...)
	}
	return names
}

// themeCursor shows the theme's cursor for the standard shape c, or for
// its fallback, over ww. It reports false when the theme has neither.
func (b *wlBackend) themeCursor(ww *wlWindow, c Cursor) bool {
	scale := max(1, min(maxThemeScale, int(math.Ceil(ww.w.scale))))
	cc := b.themeImage(c, scale)
	for cc == nil {
		next := cursorTable[c].fallback
		if next == c {
			return false
		}
		c, cc = next, b.themeImage(next, scale)
	}
	t := &b.themed
	if t.surf == nil {
		s, err := b.comp.CreateSurface()
		if err != nil {
			return false
		}
		t.surf = s
	}
	return b.pointer.SetCursorImage(b.enterSerial, t.surf, cc.img, int32(cc.scale), cc.hot) == nil
}

// themeImage returns the theme's picture for c at scale, or nil.
func (b *wlBackend) themeImage(c Cursor, scale int) *wlCustomCursor {
	k := wlThemeKey{c, scale}
	cc, ok := b.themed.images[k]
	if !ok {
		cc = b.loadThemeImage(c, scale)
		if b.themed.images == nil {
			b.themed.images = map[wlThemeKey]*wlCustomCursor{}
		}
		b.themed.images[k] = cc
	}
	return cc
}

func (b *wlBackend) loadThemeImage(c Cursor, scale int) *wlCustomCursor {
	t := &b.themed
	if t.theme == nil {
		name, size := xcursor.DefaultTheme()
		t.theme, t.size = &xcursor.Theme{Name: name}, size
	}
	img, bufScale, hot, ok := themePicture(t.theme, t.size, c, scale)
	if !ok {
		return nil
	}
	si, err := wayland.NewShmImage(b.shm, img)
	if err != nil {
		return nil
	}
	return &wlCustomCursor{si, bufScale, hot}
}

// themePicture reads shape c from theme for a cursor of size logical
// pixels on an output of whole scale: the picture nearest size*scale
// pixels, the buffer scale to show it with and the hot spot in its
// pixels.
//
// A theme that has no picture that large gets a smaller buffer scale, so
// that the compositor scales the picture up and the cursor keeps its
// size on screen. The picture is padded on the right and bottom to a
// multiple of the buffer scale, which the protocol asks for.
func themePicture(theme *xcursor.Theme, size int, c Cursor, scale int) (img *image.RGBA, bufScale int, hot image.Point, ok bool) {
	f, err := theme.LoadAny(themeNames(c)...)
	if err != nil {
		return nil, 0, image.Point{}, false
	}
	frames := f.Best(size * scale)
	if len(frames) == 0 {
		return nil, 0, image.Point{}, false
	}
	fr := frames[0]
	bufScale = max(1, min(scale, (fr.Size+size/2)/size))
	img = fr.RGBA
	w := (img.Rect.Dx() + bufScale - 1) / bufScale * bufScale
	h := (img.Rect.Dy() + bufScale - 1) / bufScale * bufScale
	if w != img.Rect.Dx() || h != img.Rect.Dy() {
		padded := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(padded, img.Rect, img, image.Point{}, draw.Src)
		img = padded
	}
	return img, bufScale, fr.Hotspot, true
}

func (b *wlBackend) closeThemeCursor() {
	t := &b.themed
	if t.surf != nil {
		t.surf.Destroy() // first, so that nothing shows the pictures
	}
	for _, cc := range t.images {
		if cc != nil {
			cc.img.Destroy()
		}
	}
	*t = wlThemeState{}
}
