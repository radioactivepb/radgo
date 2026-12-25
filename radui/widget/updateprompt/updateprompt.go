// Package updateprompt is the ready-made user interface for updates
// found by radlib's app/update: "Version 1.4.0 is available" with the
// release notes and Skip, Later and Install buttons, a download with
// progress and Cancel, and "Restart to update" once it is installed. It
// shows the flow as dialogs, as a Banner in the window, or both.
//
// It is a separate package so that widget does not depend on
// app/update.
//
// With an update.Checker, which keeps its State in the program's
// settings, Watch runs the scheduled checks and offers what they find,
// the user's Skip and Later go to the Checker, Install keeps the
// previous copy for a rollback, and WhatsNew shows the installed
// release's notes after the restart:
//
//	trial := checker.State().Trial // before Start, which may clear it
//	if errors.Is(checker.Start(), update.ErrRolledBack) {
//		update.Restart() // into the previous version
//	}
//	// ... on the UI goroutine, once the window is up:
//	checker.Healthy()
//	updateprompt.WhatsNew(root, trial, updater.Version, nil)
//	updateprompt.Watch(ctx, root, checker, nil, nil)
//
// Without a Checker, check with Updater.Check and offer the release
// with New:
//
//	rel, err := updater.Check(ctx) // off the UI goroutine
//	// ... then on the UI goroutine (Root.Post):
//	if err == nil && rel != nil && rel.Version != settings.SkippedVersion {
//		f := updateprompt.New(root, rel, &updateprompt.Options{
//			OnSkip: func(v string) { settings.SkippedVersion = v },
//		})
//		f.ShowDialog() // or put f.Banner() above the content
//	}
//
// A release with no download, as update.Forge finds, is not installed:
// when Options.Install is nil and the release has no Asset.URL but an
// https Page, the offer has "Open release page" in place of Install.
// It opens Page in the browser and then counts as Later; if the browser
// cannot be opened the Flow is Failed, and Retry tries again. Such a
// release is not signed: see update.Forge.
//
// The Flow moves through the States Available, Downloading, Ready and
// Failed, and to Dismissed when the user picks Skip or Later. Install
// downloads, verifies and applies the release with Release.Install
// (through Root.Go, so the window stays responsive and the download
// is cancelled when the window closes); Restart then calls
// update.Restart, which replaces the process. Close files and
// single-instance locks first: set Options.Restart to do that and then
// call update.Restart.
//
// The user's choices are reported to Options.Checker and through
// OnSkip and OnLater only when the user makes them (a button, Escape,
// the banner's close button); the Flow's Skip and Later methods, called
// by the program, dismiss the flow without reporting.
//
// All methods and callbacks run on the UI goroutine, except Watch's
// checks.
//
// # Status
//
// Experimental: new in 0.3, the API may change before it is marked
// stable. Opening a release page is tested with a stand-in, not with a
// real browser. The flow is tested with a stand-in for Release.Install, and
// Watch and Checker.Install with a manifest and release served from
// memory into a temporary directory; Restart and the real network are
// app/update's and are not exercised here, nor on real Windows or
// macOS machines. Screen reader output for the dialogs and the banner
// is Dialog's and Banner's.
package updateprompt

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"git.radon.win/radon/radgo/radlib/app/update"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radui/widget"
)

// State is where a Flow is.
type State uint8

// State values.
const (
	// Available: a newer version is offered (Skip, Later, Install).
	Available State = iota
	// Downloading: Install is running (Cancel).
	Downloading
	// Ready: the update is installed and takes effect on restart
	// (Restart, Later).
	Ready
	// Failed: Install or Restart failed; Err says why (Retry, Close).
	Failed
	// Dismissed: the user picked Skip or Later, or closed the prompt.
	Dismissed
)

// String returns the state's name in lower case, such as "available".
func (s State) String() string {
	switch s {
	case Available:
		return "available"
	case Downloading:
		return "downloading"
	case Ready:
		return "ready"
	case Failed:
		return "failed"
	case Dismissed:
		return "dismissed"
	}
	return fmt.Sprintf("State(%d)", uint8(s))
}

// Strings holds the flow's texts. An empty field means its English
// default, shown in the field's comment; %s marks where the version
// goes, and %d the percentage.
type Strings struct {
	Title         string // "Update available"
	Available     string // "Version %s is available."
	Downloading   string // "Downloading version %s…"
	Progress      string // "Downloading version %s… %d%%"
	Ready         string // "Version %s is installed. Restart to use it."
	Failed        string // "The update failed: " (the error follows)
	Managed       string // "This copy is updated by the system's package manager."
	Install       string // "Install"
	Skip          string // "Skip this version"
	Later         string // "Later"
	Cancel        string // "Cancel"
	Restart       string // "Restart now"
	Retry         string // "Retry"
	Close         string // "Close"
	DownloadTitle string // "Updating"
	ReadyTitle    string // "Update ready"
	FailedTitle   string // "Update failed"
	ReleaseNotes  string // "Release notes"
	WhatsNew      string // "What's new in version %s"
	OpenPage      string // "Open release page"
	OpenFailed    string // "The release page could not be opened: " (the error follows)
}

var english = Strings{
	Title:         "Update available",
	Available:     "Version %s is available.",
	Downloading:   "Downloading version %s…",
	Progress:      "Downloading version %s… %d%%",
	Ready:         "Version %s is installed. Restart to use it.",
	Failed:        "The update failed: ",
	Managed:       "This copy is updated by the system's package manager.",
	Install:       "Install",
	Skip:          "Skip this version",
	Later:         "Later",
	Cancel:        "Cancel",
	Restart:       "Restart now",
	Retry:         "Retry",
	Close:         "Close",
	DownloadTitle: "Updating",
	ReadyTitle:    "Update ready",
	FailedTitle:   "Update failed",
	ReleaseNotes:  "Release notes",
	WhatsNew:      "What's new in version %s",
	OpenPage:      "Open release page",
	OpenFailed:    "The release page could not be opened: ",
}

// Options configures New. A nil *Options means the zero Options.
type Options struct {
	// Checker, if set, gets the user's choices: "Skip this version"
	// calls Checker.Skip and Later (or closing the prompt) calls
	// Checker.Later, before OnSkip and OnLater. When Install is nil,
	// the release is installed with Checker.Install, which keeps the
	// previous version for a rollback and records the trial.
	Checker *update.Checker

	// OnSkip is called with the release's version when the user picks
	// "Skip this version". Without a Checker the app should remember it
	// and not offer that version again. Flow.Skip does not call it.
	OnSkip func(version string)
	// OnLater is called when the user picks Later, Close or Escape, or
	// closes the banner, without installing. Flow.Later does not call
	// it.
	OnLater func()
	// OnState is called after every change of state.
	OnState func(State)

	// Install downloads and installs the release, calling progress as
	// bytes arrive (total 0 or less when unknown). It runs off the UI
	// goroutine. Nil means Checker.Install when Checker is set, else
	// the release's Install method.
	Install func(ctx context.Context, progress func(done, total int64)) error
	// Restart restarts the program into the installed update and
	// returns only on failure. Nil means update.Restart. Set it to
	// close files, sockets and single-instance locks first.
	Restart func() error

	// Strings replaces the English texts; see Strings.
	Strings Strings
	// NotesHeight caps the height of the release notes in the dialog,
	// in logical pixels, beyond which they scroll. Zero means
	// DefaultNotesHeight.
	NotesHeight float64
}

// DefaultNotesHeight is the release notes' height cap, in logical
// pixels, when Options.NotesHeight is zero.
const DefaultNotesHeight = 240

// Flow is one release offered to the user. Make it with New; the zero
// Flow is not usable.
type Flow struct {
	root  *widget.Root
	rel   *update.Release
	opt   Options
	str   Strings
	state State
	err   error
	task  *widget.Task
	pct   int  // download percentage, -1 when unknown
	done  bool // the update is installed; a failure since is Restart's

	dialogs bool           // the flow is shown as dialogs
	dlg     *widget.Dialog // the dialog showing, if any
	bar     *widget.ProgressBar
	label   *widget.Label // the dialog's status line while downloading
	banner  *widget.Banner
}

// New returns a Flow offering rel in root, in state Available. Nothing
// is shown until ShowDialog is called or Banner is put in the layout.
func New(root *widget.Root, rel *update.Release, opt *Options) *Flow {
	f := &Flow{root: root, rel: rel, pct: -1}
	if opt != nil {
		f.opt = *opt
	}
	f.str = f.opt.Strings
	fillStrings(&f.str)
	return f
}

func fillStrings(s *Strings) {
	pairs := []struct {
		dst *string
		def string
	}{
		{&s.Title, english.Title}, {&s.Available, english.Available},
		{&s.Downloading, english.Downloading}, {&s.Progress, english.Progress},
		{&s.Ready, english.Ready}, {&s.Failed, english.Failed},
		{&s.Managed, english.Managed}, {&s.Install, english.Install},
		{&s.Skip, english.Skip}, {&s.Later, english.Later},
		{&s.Cancel, english.Cancel}, {&s.Restart, english.Restart},
		{&s.Retry, english.Retry}, {&s.Close, english.Close},
		{&s.DownloadTitle, english.DownloadTitle}, {&s.ReadyTitle, english.ReadyTitle},
		{&s.FailedTitle, english.FailedTitle}, {&s.ReleaseNotes, english.ReleaseNotes},
		{&s.WhatsNew, english.WhatsNew}, {&s.OpenPage, english.OpenPage},
		{&s.OpenFailed, english.OpenFailed},
	}
	for _, p := range pairs {
		if *p.dst == "" {
			*p.dst = p.def
		}
	}
}

// Release returns the release being offered.
func (f *Flow) Release() *update.Release { return f.rel }

// State returns the flow's state.
func (f *Flow) State() State { return f.state }

// Err returns why the flow is Failed, else nil. A release that a
// package manager updates fails with an error wrapping
// update.ErrManaged.
func (f *Flow) Err() error {
	if f.state != Failed {
		return nil
	}
	return f.err
}

// Message returns the line the flow shows for its state, such as
// "Version 1.4.0 is available.", or "" when Dismissed.
func (f *Flow) Message() string {
	v := f.rel.Version
	switch f.state {
	case Available:
		return fmt.Sprintf(f.str.Available, v)
	case Downloading:
		if f.pct >= 0 {
			return fmt.Sprintf(f.str.Progress, v, f.pct)
		}
		return fmt.Sprintf(f.str.Downloading, v)
	case Ready:
		return fmt.Sprintf(f.str.Ready, v)
	case Failed:
		if errors.Is(f.err, update.ErrManaged) {
			return f.str.Managed
		}
		if f.pageOnly() {
			return f.str.OpenFailed + f.err.Error()
		}
		return f.str.Failed + f.err.Error()
	}
	return ""
}

// Install starts the download and install, in state Available or
// Failed (where it retries); otherwise it does nothing. The flow is
// Downloading until it ends in Ready or Failed; Cancel stops it. When
// it was Restart that failed, the update is already installed, and
// Install retries Restart instead of downloading again. For a release
// with no download (see the package doc) it opens the release's page
// instead.
func (f *Flow) Install() {
	if f.state != Available && f.state != Failed {
		return
	}
	if f.pageOnly() {
		f.openPage()
		return
	}
	if f.state == Failed && f.done {
		f.state = Ready // no dialog or banner for it: Restart moves on
		f.Restart()
		return
	}
	f.err, f.pct = nil, -1
	install := f.opt.Install
	if install == nil && f.opt.Checker != nil {
		c, rel := f.opt.Checker, f.rel
		install = func(ctx context.Context, progress func(done, total int64)) error {
			return c.Install(ctx, rel, progress)
		}
	}
	if install == nil {
		install = f.rel.Install
	}
	f.task = f.root.Go(nil, func(ctx context.Context, report func(widget.TaskProgress)) error {
		return install(ctx, func(done, total int64) {
			p := widget.TaskProgress{Fraction: -1}
			if total > 0 {
				p.Fraction = float64(done) / float64(total)
			}
			report(p)
		})
	}, &widget.TaskOptions{
		Name:       fmt.Sprintf(f.str.Downloading, f.rel.Version),
		OnProgress: f.progress,
		OnDone:     f.installed,
	})
	f.setState(Downloading)
}

// openURL opens a release's page; tests replace it.
var openURL = assoc.Open

// pageOnly reports whether the release can only be looked at: it has no
// download, the app brings no Install of its own, and its page is https.
func (f *Flow) pageOnly() bool {
	if f.opt.Install != nil || f.rel.Asset.URL != "" {
		return false
	}
	u, err := url.Parse(f.rel.Page)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// openPage opens the release's page off the UI goroutine and then
// dismisses the flow as the user's Later.
func (f *Flow) openPage() {
	if f.task != nil {
		return // already opening
	}
	page, open := f.rel.Page, openURL
	f.task = f.root.Go(nil, func(ctx context.Context, _ func(widget.TaskProgress)) error {
		return open(ctx, page)
	}, &widget.TaskOptions{Name: f.str.OpenPage, OnDone: f.opened})
}

func (f *Flow) opened(err error) {
	f.task = nil
	if f.state == Dismissed {
		return
	}
	switch {
	case err == nil:
		f.userLater()
	case errors.Is(err, context.Canceled):
		// The window closing: the offer stays.
	default:
		f.err = err
		f.setState(Failed)
	}
}

// installLabel is the text of the button that runs Install.
func (f *Flow) installLabel() string {
	if f.pageOnly() {
		return f.str.OpenPage
	}
	return f.str.Install
}

func (f *Flow) progress(p widget.TaskProgress) {
	if f.state != Downloading {
		return
	}
	pct := -1
	if p.Fraction >= 0 {
		pct = int(p.Fraction * 100)
	}
	if pct == f.pct {
		return
	}
	f.pct = pct
	if f.bar != nil {
		f.bar.SetValue(p.Fraction)
	}
	if f.label != nil {
		f.label.SetText(f.Message())
	}
	if f.banner != nil {
		f.banner.SetText(f.Message())
	}
}

func (f *Flow) installed(err error) {
	f.task = nil
	if f.state != Downloading {
		return // dismissed with Later while it ran
	}
	switch {
	case err == nil:
		f.done = true
		f.setState(Ready)
	case errors.Is(err, context.Canceled):
		// Cancel, or the window closing: back to the offer.
		f.setState(Available)
	default:
		f.err = err
		f.setState(Failed)
	}
}

// Cancel stops a download in progress; the flow goes back to
// Available once the install has returned. It does nothing in other
// states.
func (f *Flow) Cancel() {
	if f.task != nil {
		f.task.Cancel()
	}
}

// Skip dismisses the flow, as "Skip this version" does, but without
// reporting it: the user's Skip calls Checker.Skip and OnSkip, Skip
// does not. It does nothing while Downloading or once Dismissed.
func (f *Flow) Skip() { f.skip(false) }

// skip is Skip; user reports the choice to Checker and OnSkip.
func (f *Flow) skip(user bool) {
	if f.state == Downloading || f.state == Dismissed {
		return
	}
	f.setState(Dismissed)
	if !user {
		return
	}
	if f.opt.Checker != nil {
		f.opt.Checker.Skip(f.rel.Version)
	}
	if f.opt.OnSkip != nil {
		f.opt.OnSkip(f.rel.Version)
	}
}

// userSkip is the user's "Skip this version".
func (f *Flow) userSkip() { f.skip(true) }

// Later dismisses the flow, as the Later button does, but without
// reporting it: the user's Later calls Checker.Later and OnLater, Later
// does not. While Downloading it cancels the download first. An update
// already installed (Ready) stays installed and takes effect at the
// next start.
func (f *Flow) Later() { f.later(false) }

// later is Later; user reports the choice to Checker and OnLater.
func (f *Flow) later(user bool) {
	if f.state == Dismissed {
		return
	}
	f.Cancel()
	f.setState(Dismissed)
	if !user {
		return
	}
	if f.opt.Checker != nil {
		f.opt.Checker.Later()
	}
	if f.opt.OnLater != nil {
		f.opt.OnLater()
	}
}

// userLater is the user's Later, Close, Escape or banner close.
func (f *Flow) userLater() { f.later(true) }

// Restart restarts the program into the installed update, in state
// Ready; in other states it does nothing and returns nil. It returns
// only on failure, and then the flow is Failed with that error.
func (f *Flow) Restart() error {
	if f.state != Ready {
		return nil
	}
	restart := f.opt.Restart
	if restart == nil {
		restart = update.Restart
	}
	err := restart()
	if err == nil {
		// A stand-in Restart that returned: nothing more to show.
		f.setState(Dismissed)
		return nil
	}
	f.err = err
	f.setState(Failed)
	return err
}

func (f *Flow) setState(s State) {
	f.state = s
	f.updateBanner()
	f.updateDialog()
	if f.opt.OnState != nil {
		f.opt.OnState(s)
	}
}

// Banner returns the flow as a banner, made on the first call: put it
// above the window's content (widget.Column(f.Banner(), content)). It
// follows the flow's state, with the actions of each state, and hides
// once the flow is Dismissed; its close button is Later. Downloads show
// their percentage in its text.
func (f *Flow) Banner() *widget.Banner {
	if f.banner == nil {
		f.banner = widget.NewBanner(widget.BannerInfo, "")
		f.banner.OnClose = f.userLater
		f.updateBanner()
	}
	return f.banner
}

func (f *Flow) updateBanner() {
	b := f.banner
	if b == nil {
		return
	}
	b.ClearActions()
	if f.state == Dismissed {
		b.SetHidden(true)
		return
	}
	kind := widget.BannerInfo
	switch f.state {
	case Available:
		b.AddAction(f.installLabel(), f.Install).Kind = widget.ButtonPrimary
		b.AddAction(f.str.Skip, f.userSkip)
	case Downloading:
		b.AddAction(f.str.Cancel, f.Cancel)
	case Ready:
		b.AddAction(f.str.Restart, func() { f.Restart() }).Kind = widget.ButtonPrimary
	case Failed:
		kind = widget.BannerError
		if !errors.Is(f.err, update.ErrManaged) {
			b.AddAction(f.str.Retry, f.Install)
		}
	}
	b.SetKind(kind)
	b.SetText(f.Message())
	b.SetHidden(false)
}

// ShowDialog shows the flow as dialogs, one per state: the offer with
// the release notes, the download's progress, "Restart now", or the
// error. Closing one with Later or Close dismisses the flow, and so
// does Escape, except in the download's dialog, where Escape is Cancel
// (back to the offer). After Dismissed it does nothing.
func (f *Flow) ShowDialog() {
	if f.state == Dismissed {
		return
	}
	f.dialogs = true
	f.updateDialog()
}

// closeDialog closes the dialog showing, if any.
func (f *Flow) closeDialog() {
	if f.dlg != nil {
		d := f.dlg
		f.dlg, f.bar, f.label = nil, nil, nil
		d.Close()
	}
}

func (f *Flow) updateDialog() {
	f.closeDialog()
	if !f.dialogs {
		return
	}
	var d *widget.Dialog
	msg := widget.NewParagraph(f.Message())
	switch f.state {
	case Available:
		body := widget.Column(msg).WithGap(12)
		if f.rel.Notes != "" {
			body.Add(widget.NewLabel(f.str.ReleaseNotes), notesView(f.rel.Notes, f.opt.NotesHeight))
		}
		d = widget.NewDialog(f.str.Title, body)
		d.AddButton(f.str.Skip, widget.ButtonNormal, f.dialogAction(f.userSkip))
		d.AddButton(f.str.Later, widget.ButtonNormal, f.dialogAction(f.userLater))
		d.AddButton(f.installLabel(), widget.ButtonPrimary, f.dialogAction(f.Install))
	case Downloading:
		f.label = msg
		f.bar = widget.NewProgressBar(-1)
		d = widget.NewDialog(f.str.DownloadTitle, widget.Column(msg, f.bar).WithGap(12))
		d.AddButton(f.str.Cancel, widget.ButtonNormal, f.dialogAction(f.Cancel))
	case Ready:
		d = widget.NewDialog(f.str.ReadyTitle, msg)
		d.AddButton(f.str.Later, widget.ButtonNormal, f.dialogAction(f.userLater))
		d.AddButton(f.str.Restart, widget.ButtonPrimary, f.dialogAction(func() { f.Restart() }))
	case Failed:
		d = widget.NewDialog(f.str.FailedTitle, msg)
		d.AddButton(f.str.Close, widget.ButtonNormal, f.dialogAction(f.userLater))
		if !errors.Is(f.err, update.ErrManaged) {
			d.AddButton(f.str.Retry, widget.ButtonPrimary, f.dialogAction(f.Install))
		}
	default: // Dismissed
		f.dialogs = false
		return
	}
	if f.state == Downloading {
		d.OnCancel = f.Cancel
	} else {
		d.OnCancel = f.userLater
	}
	f.dlg = d
	f.root.ShowDialog(d)
	if d.Default != nil {
		// The first button would get the focus, and Enter would skip
		// the release; start on Install, Restart or Retry instead.
		f.root.SetFocus(d.Default)
	}
}

// dialogAction wraps a flow action for Dialog.AddButton: the flow
// replaces or closes the dialog itself, so the button never does.
func (f *Flow) dialogAction(fn func()) func() bool {
	return func() bool { fn(); return false }
}
