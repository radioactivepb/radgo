//go:build linux

package window

import "strings"

// GNOME's setting for the title bars' buttons, such as
// "close,minimize:appmenu".
const (
	gnomeWM         = "org.gnome.desktop.wm.preferences"
	buttonLayoutKey = "button-layout"
)

// onDesktop reports whether XDG_CURRENT_DESKTOP, a list, names a desktop.
func onDesktop(getenv func(string) string, name string) bool {
	for _, d := range strings.Split(getenv("XDG_CURRENT_DESKTOP"), ":") {
		if strings.EqualFold(strings.TrimSpace(d), name) {
			return true
		}
	}
	return false
}

// kdeTitleButtons reads KWin's settings. KWin has the same letters and
// defaults for every decoration.
func kdeTitleButtons(getenv func(string) string, read func(string) ([]byte, error)) TitleButtonLayout {
	value := kdeSettings(getenv, read)
	side := func(key, unset string) (out []TitleButton) {
		for _, c := range value("kwinrc", kdeDecoration, key, unset) {
			switch c {
			case 'I':
				out = append(out, TitleButtonMinimize)
			case 'A':
				out = append(out, TitleButtonMaximize)
			case 'X':
				out = append(out, TitleButtonClose)
			}
		}
		return out
	}
	return TitleButtonLayout{side("ButtonsOnLeft", "MS"), side("ButtonsOnRight", "HIAX")}.once()
}

// gnomeTitleButtons reads GNOME's setting. Without a colon all are at the
// left.
func gnomeTitleButtons(v any) (l TitleButtonLayout, ok bool) {
	s, ok := v.(string)
	if !ok {
		return l, false
	}
	side := func(s string) (out []TitleButton) {
		for _, name := range strings.Split(s, ",") {
			switch strings.TrimSpace(name) {
			case "minimize":
				out = append(out, TitleButtonMinimize)
			case "maximize":
				out = append(out, TitleButtonMaximize)
			case "close":
				out = append(out, TitleButtonClose)
			}
		}
		return out
	}
	left, right, _ := strings.Cut(s, ":")
	return TitleButtonLayout{side(left), side(right)}.once(), true
}

// once returns l with only the first of each button.
func (l TitleButtonLayout) once() TitleButtonLayout {
	var seen [TitleButtonClose + 1]bool
	first := func(bs []TitleButton) (out []TitleButton) {
		for _, b := range bs {
			if !seen[b] {
				seen[b] = true
				out = append(out, b)
			}
		}
		return out
	}
	l.Left = first(l.Left)
	l.Right = first(l.Right)
	return l
}

// titleButtons returns the desktop's title bar buttons as far as they are
// known.
func (d *portalDesktop) titleButtons() TitleButtonLayout {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.buttons
}

// setTitleButtons takes over GNOME's setting v and tells the app if it is
// news.
func (d *portalDesktop) setTitleButtons(v any) {
	l, ok := gnomeTitleButtons(v)
	if !ok {
		return
	}
	d.mu.Lock()
	news := !l.equal(d.buttons)
	d.buttons = l
	d.mu.Unlock()
	if news {
		d.app.Post(TitleButtonsEvent{TitleButtonLayout{l.Left, l.Right}})
	}
}
