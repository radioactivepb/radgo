package window

import (
	"runtime"
	"slices"
)

// TitleButton is one of the buttons in a window's title bar.
//
// Experimental: new in 1.3.
type TitleButton uint8

// TitleButton values.
//
// Experimental: new in 1.3.
const (
	TitleButtonMinimize TitleButton = iota
	TitleButtonMaximize
	TitleButtonClose
)

// TitleButtonLayout says which buttons the desktop's title bars have at each
// end, each list from left to right.
//
// Experimental: new in 1.3.
type TitleButtonLayout struct {
	Left, Right []TitleButton
}

// TitleButtonsEvent reports that App.TitleButtons has changed: on GNOME soon
// after the app starts, if the setting isn't what TitleButtons says until
// then, and when the user changes it. It concerns every window; Target is nil.
//
// Experimental: new in 1.3.
type TitleButtonsEvent struct{ Layout TitleButtonLayout }

// Target returns the window the event is for (Event).
func (TitleButtonsEvent) Target() *Window { return nil }

// TitleButtons returns the buttons of the desktop's own title bars, for an
// app that draws its own (package widget's TitleBar follows it):
//
//   - KDE: the buttons chosen in the settings of the window decoration, read
//     once, when the app starts.
//   - GNOME: its button-layout setting, read through the settings portal.
//     Without a change there it has a close button only. Until the portal
//     has answered, and where there is none, it is as on other desktops.
//   - macOS: close, minimize and zoom at the left. The system draws them,
//     in a window with a custom title bar too (Window.SystemButtons).
//   - Windows and other desktops: minimize, maximize and close at the right.
//
// Other buttons a desktop can have, such as the window menu, are left out.
// The lists may be empty; they are the caller's to keep.
//
// Experimental: new in 1.3.
func (a *App) TitleButtons() TitleButtonLayout {
	l := defaultTitleButtons()
	if d, ok := a.desk.(titleButtonser); ok {
		l = d.titleButtons()
	}
	return TitleButtonLayout{slices.Clone(l.Left), slices.Clone(l.Right)}
}

// titleButtonser is a desktop whose title bar buttons the user can arrange.
type titleButtonser interface {
	titleButtons() TitleButtonLayout
}

func defaultTitleButtons() TitleButtonLayout {
	if runtime.GOOS == "darwin" {
		return TitleButtonLayout{Left: []TitleButton{TitleButtonClose, TitleButtonMinimize, TitleButtonMaximize}}
	}
	return TitleButtonLayout{Right: []TitleButton{TitleButtonMinimize, TitleButtonMaximize, TitleButtonClose}}
}

func (l TitleButtonLayout) equal(o TitleButtonLayout) bool {
	return slices.Equal(l.Left, o.Left) && slices.Equal(l.Right, o.Right)
}
