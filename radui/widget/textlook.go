package widget

import (
	"runtime"
	"sync"

	"git.radon.win/radon/radgo/radlib/font/fontconfig"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// TextRendering says how text should be fitted to a screen's pixels:
// values for text.Renderer's fields of the same names. The zero value is
// unhinted grey text. More fields may be added.
type TextRendering struct {
	Hinting   text.Hinting   // as text.Renderer.Hinting
	Subpixel  text.Subpixel  // as text.Renderer.Subpixel
	LCDFilter text.LCDFilter // as text.Renderer.LCDFilter
}

// TextRenderingHost is implemented by hosts that say how text should be
// fitted to their screen's pixels. The Root asks before each frame and
// repaints everything when the answer changes. The subpixel order is used
// only for what Frame paints into the host's own framebuffer.
//
// A *window.Window needs no such method: for one the Root follows the
// desktop's text settings on Linux and the BSDs (sysfont.Rendering), hints
// always on Windows and never on macOS, and asks which subpixels the
// screen has (window.Window.Subpixel). Without either,
// as in tests with an offscreen host, text is drawn unhinted in grey.
type TextRenderingHost interface {
	// TextRendering returns how to draw text now.
	TextRendering() TextRendering
}

// textLook is how text is fitted to pixels.
type textLook struct {
	hinting  text.Hinting
	subpixel text.Subpixel
	filter   text.LCDFilter
}

// desktopRendering is the desktop's setting. It is asked for no family in
// particular, since a Root draws all its fonts one way.
var desktopRendering = sync.OnceValue(func() fontconfig.Rendering { return sysfont.Rendering("") })

// hostTextLook returns the look for text in h's framebuffer, as the theme
// allows.
func (r *Root) hostTextLook(h any) textLook {
	var l textLook
	switch h := h.(type) {
	case TextRenderingHost:
		t := h.TextRendering()
		l = textLook{t.Hinting, t.Subpixel, t.LCDFilter}
	case *window.Window:
		if runtime.GOOS == "windows" {
			l = windowsTextLook(h.Subpixel())
		} else {
			l = desktopTextLook(desktopRendering(), h.Subpixel())
		}
	}
	if r.theme.NoTextHinting {
		l.hinting = text.HintingNone
	}
	if r.theme.NoSubpixelText {
		l.subpixel = text.SubpixelNone
	}
	return l
}

// desktopTextLook combines the desktop's settings with what the window
// knows of its screen. The desktop says whether; the screen, when it
// knows, says in which order, or that it can't be done.
func desktopTextLook(d fontconfig.Rendering, screen window.Subpixel) textLook {
	var l textLook
	if d.Hinting != fontconfig.Off {
		switch d.HintStyle {
		case fontconfig.HintSlight, fontconfig.HintMedium, fontconfig.HintFull:
			l.hinting = text.HintingSlight
		}
	}
	if d.LCDFilter == fontconfig.LCDLight {
		l.filter = text.LCDFilterLight
	}
	if d.Antialias == fontconfig.Off {
		return l
	}
	switch d.Subpixel {
	case fontconfig.SubpixelRGB:
		l.subpixel = text.SubpixelRGB
	case fontconfig.SubpixelBGR:
		l.subpixel = text.SubpixelBGR
	default:
		return l
	}
	switch screen {
	case window.SubpixelNone:
		l.subpixel = text.SubpixelNone
	case window.SubpixelRGB:
		l.subpixel = text.SubpixelRGB
	case window.SubpixelBGR:
		l.subpixel = text.SubpixelBGR
	}
	return l
}

// popupTextLook returns the look for text in l's popup window, which may
// be on another screen than the window.
func (r *Root) popupTextLook(l *Layer) textLook {
	if w, ok := l.win.(*window.Window); ok {
		return r.hostTextLook(w)
	}
	return r.hostTextLook(r.host)
}

// windowsTextLook is Windows' own way: letters are fitted to pixel rows
// always, and ClearType's filter is the light one (a third of the coverage
// to each side) where the user has it on.
func windowsTextLook(screen window.Subpixel) textLook {
	l := textLook{hinting: text.HintingSlight, filter: text.LCDFilterLight}
	switch screen {
	case window.SubpixelRGB:
		l.subpixel = text.SubpixelRGB
	case window.SubpixelBGR:
		l.subpixel = text.SubpixelBGR
	}
	return l
}

// syncTextLook repaints everything when the look of text has changed: the
// window moved to another screen, or the theme's switches were set.
func (r *Root) syncTextLook() {
	if l := r.hostTextLook(r.host); l != r.textLook {
		r.textLook = l
		r.damageAll()
	}
	for _, l := range r.layers {
		if l.win == nil {
			continue
		}
		if k := r.popupTextLook(l); k != l.textLook {
			l.textLook = k
			l.pdirty = true
		}
	}
}

// onScreen runs paint, which paints a frame on c, the host's framebuffer
// or canvas.
func (r *Root) onScreen(c gfx.Canvas, paint func()) {
	r.screen = c
	defer func() { r.screen = nil }() // also when a widget panics
	paint()
}

// textRenderer returns the Root's text renderer set up for painting on c
// as the theme and the host ask. The glyph cache keys on the settings, so
// switching them needs no flush.
//
// Text gets subpixel antialiasing only on what the host shows
// (r.screen): any other surface may be scaled, blurred or saved.
func (r *Root) textRenderer(c gfx.Canvas, l textLook) *text.Renderer {
	t := r.text
	t.NoGamma, t.NoStemDarkening = r.theme.NoTextGamma, r.theme.NoStemDarkening
	t.Hinting, t.Subpixel, t.LCDFilter = l.hinting, l.subpixel, l.filter
	if c != r.screen {
		t.Subpixel = text.SubpixelNone
	}
	return t
}
