package window

import (
	"errors"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// ColorScheme is the desktop's light or dark preference.
type ColorScheme uint8

// ColorScheme values.
const (
	NoPreference ColorScheme = iota
	PreferDark
	PreferLight
)

// AppearanceEvent reports the desktop's appearance settings: once soon
// after the app starts, if the desktop says, and whenever they change.
// It concerns every window; Target is nil.
type AppearanceEvent struct {
	// Scheme is the light or dark preference (NoPreference when the
	// desktop states none); HighContrast is the accessibility setting.
	Scheme       ColorScheme
	HighContrast bool
	Accent       gfx.Color // the user's accent colour, if HasAccent
	HasAccent    bool
	// TextScale is the desktop's text size setting as a factor (1 is
	// normal, 1.25 a quarter larger): GNOME's text-scaling-factor, read
	// through the settings portal, and the "Text size" of Windows'
	// accessibility settings. It is 0 where the desktop states none
	// (macOS, KDE, a portal that does not pass GNOME's settings on).
	// widget.Root zooms its UI by it only when Root.FollowTextScale is
	// set (off by default). Untested on a real desktop: reading it, and
	// its change events (the portal's SettingChanged; WM_SETTINGCHANGE
	// on Windows), have not been run on GNOME or Windows yet.
	TextScale float64
	// ReduceMotion is the desktop's request to keep animation to a
	// minimum, an accessibility setting. On Linux it is read through
	// the settings portal: the standard org.freedesktop.appearance
	// reduced-motion key (1, xdg-desktop-portal 1.21 and later),
	// GNOME's enable-animations turned off, or KDE's
	// AnimationDurationFactor set to 0 (instant); any of them asks for
	// it. Elsewhere it is "Animation effects" turned off in
	// Windows' accessibility settings (SPI_GETCLIENTAREAANIMATION), and
	// macOS's "Reduce motion". widget.Root honours it (see
	// Root.ReducedMotion). Experimental (2.1); untested on a real
	// desktop: reading it, and its change events, have not been run on
	// GNOME, KDE, Windows or macOS yet.
	ReduceMotion bool
}

// Target returns the window the event is for (Event).
func (AppearanceEvent) Target() *Window { return nil }

// Appearance returns the latest appearance settings the app knows of
// (all zero until the desktop has answered).
func (a *App) Appearance() AppearanceEvent {
	if a.desk == nil {
		return AppearanceEvent{}
	}
	return a.desk.appearance()
}

// FileDialogMode says what a file dialog chooses.
type FileDialogMode uint8

const (
	OpenFile   FileDialogMode = iota // one existing file
	OpenFiles                        // one or more existing files
	OpenFolder                       // one folder
	SaveFile                         // a file name to save to
)

// FileFilter is a named file type for a file dialog. A file matches when
// it matches any glob pattern ("*.png") or MIME type ("image/png",
// "image/*"). macOS uses only the patterns of the form "*.ext".
type FileFilter struct {
	// Name is shown in the dialog ("Images"); Patterns and MIMEs are
	// what it matches.
	Name     string
	Patterns []string
	MIMEs    []string
}

// FileDialog describes a native file dialog. Only Mode is required.
type FileDialog struct {
	// Mode says what is chosen. Title and AcceptLabel, if not empty,
	// replace the dialog's title and its accept button's label;
	// Filters, if any, are the file types offered.
	Mode        FileDialogMode
	Title       string
	AcceptLabel string
	Filters     []FileFilter
	// Filter indexes the filter selected at first.
	Filter int
	// Folder is the folder to start in.
	Folder string
	// Name is the suggested file name, for SaveFile.
	Name string
	// File is the file being saved again, for "Save As" (SaveFile).
	File string
}

// FileDialogEvent reports the result of a dialog shown with
// ShowFileDialog.
type FileDialogEvent struct {
	// Window is the window the dialog belongs to.
	Window *Window
	ID     int // as ShowFileDialog returned
	// Paths are the chosen files or folder.
	Paths []string
	// Filter indexes the filter the user had selected, or is -1.
	Filter int
	// Err is ErrDialogCancelled when the user dismissed the dialog,
	// ErrNoFileDialogs when the desktop offers none, or another error.
	Err error
}

// Target returns the window the event is for (Event).
func (e FileDialogEvent) Target() *Window { return e.Window }

// Errors a FileDialogEvent carries.
var (
	ErrDialogCancelled = errors.New("window: dialog cancelled")
	ErrNoFileDialogs   = errors.New("window: the desktop has no file dialog service")
)

// ShowFileDialog opens the desktop's own file dialog for the window and
// returns at once (on macOS, once the user has answered). The answer
// comes as a FileDialogEvent carrying the returned ID. Closing the
// window closes its dialogs.
func (w *Window) ShowFileDialog(d FileDialog) int {
	a := w.app
	a.dialogID++
	id := a.dialogID
	if a.desk == nil || w.closed {
		a.push(FileDialogEvent{Window: w, ID: id, Filter: -1, Err: ErrNoFileDialogs})
		return id
	}
	a.desk.fileDialog(w, id, d)
	return id
}

// Post queues an event for Poll, waking it if it is waiting. Unlike
// every other method, Post may be called from any goroutine: it is how
// work done elsewhere reports back to the event loop. Events of the
// app's own types are delivered as they are.
func (a *App) Post(e Event) {
	a.pmu.Lock()
	a.posted = append(a.posted, e)
	a.pmu.Unlock()
	if a.be != nil {
		a.be.wake()
	}
}

// takePosted moves posted events into the queue.
func (a *App) takePosted() {
	a.pmu.Lock()
	a.queue = append(a.queue, a.posted...)
	a.pushed += uint64(len(a.posted))
	a.posted = nil
	a.pmu.Unlock()
}

// desktop is a platform's desktop services: settings and dialogs.
type desktop interface {
	appearance() AppearanceEvent
	fileDialog(w *Window, id int, d FileDialog)
	windowClosed(w *Window)
	close()
}
