//go:build windows

package window

import (
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx"
)

// winDesktop reads the light/dark choice and accent colour from the
// registry (re-read on WM_SETTINGCHANGE), styles title bars to match,
// and shows the common file dialogs.
type winDesktop struct {
	b    *winBackend
	look AppearanceEvent
}

func newDesktop(a *App) desktop {
	wa, ok := a.be.(winApp)
	if !ok {
		return nil
	}
	b := wa.b
	d := &winDesktop{b: b}
	b.ui.call(func() {
		b.desk = d
		d.look = readAppearance()
		for _, ww := range b.windows {
			d.styleWindow(ww)
		}
	})
	a.push(d.look)
	return d
}

const (
	personalizeKey = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	dwmKey         = `Software\Microsoft\Windows\DWM`
	// accessibilityKey holds TextScaleFactor, the "Text size" of the
	// accessibility settings in percent (100 to 225).
	accessibilityKey = `Software\Microsoft\Accessibility`

	spiGetHighContrast = 0x0042
	hcfHighContrastOn  = 0x1

	// spiGetClientAreaAnimation reads "Animation effects" (Settings,
	// Accessibility, Visual effects): a BOOL, FALSE asks for reduced
	// motion.
	spiGetClientAreaAnimation = 0x1042
)

type highContrast struct {
	size   uint32
	flags  uint32
	scheme uintptr
}

func readAppearance() AppearanceEvent {
	look := AppearanceEvent{Scheme: NoPreference}
	if v, err := win32.RegDWORD(win32.HKEY_CURRENT_USER, personalizeKey, "AppsUseLightTheme"); err == nil {
		look.Scheme = PreferDark
		if v != 0 {
			look.Scheme = PreferLight
		}
	}
	hc := highContrast{size: uint32(unsafe.Sizeof(highContrast{}))}
	if win32.SystemParametersInfo(spiGetHighContrast, hc.size, unsafe.Pointer(&hc), 0) == nil {
		look.HighContrast = hc.flags&hcfHighContrastOn != 0
	}
	// AccentColor is 0xAABBGGRR; the colorization colour is 0xAARRGGBB.
	if v, err := win32.RegDWORD(win32.HKEY_CURRENT_USER, dwmKey, "AccentColor"); err == nil {
		look.Accent, look.HasAccent = gfx.RGB(uint8(v), uint8(v>>8), uint8(v>>16)), true
	} else if v, err := win32.DwmGetColorizationColor(); err == nil {
		look.Accent, look.HasAccent = gfx.RGB(uint8(v>>16), uint8(v>>8), uint8(v)), true
	}
	if v, err := win32.RegDWORD(win32.HKEY_CURRENT_USER, accessibilityKey, "TextScaleFactor"); err == nil {
		look.TextScale = textScalePercent(v)
	}
	var anims int32 // a BOOL
	if win32.SystemParametersInfo(spiGetClientAreaAnimation, 0, unsafe.Pointer(&anims), 0) == nil {
		look.ReduceMotion = anims == 0
	}
	return look
}

// refresh re-reads the settings after WM_SETTINGCHANGE.
func (d *winDesktop) refresh() {
	look := readAppearance()
	if look == d.look {
		return
	}
	d.look = look
	for _, ww := range d.b.windows {
		d.styleWindow(ww)
	}
	d.b.app.push(look)
}

// styleWindow gives the title bar the desktop's light or dark look
// (Windows 10 2004 and later; older versions ignore it).
func (d *winDesktop) styleWindow(ww *winWindow) {
	dark := uint32(0)
	if d.look.Scheme == PreferDark {
		dark = 1
	}
	_ = win32.DwmSetWindowAttribute(ww.hwnd, win32.DWMWA_USE_IMMERSIVE_DARK_MODE, dark)
}

func (d *winDesktop) appearance() AppearanceEvent { return d.look }

func (d *winDesktop) windowClosed(*Window) {}
func (d *winDesktop) close()               {}

// fileDialog queues the dialog for pump to run (runDialog,
// windialog_windows.go), so ShowFileDialog returns at once.
func (d *winDesktop) fileDialog(w *Window, id int, fd FileDialog) {
	// The app may change its filters while the dialog waits.
	fd.Filters = slices.Clone(fd.Filters)
	for i := range fd.Filters {
		fd.Filters[i].Patterns = slices.Clone(fd.Filters[i].Patterns)
	}
	d.b.ui.call(func() { d.b.dialogs = append(d.b.dialogs, &winDialog{w: w, id: id, fd: fd}) })
}

// showFileDialog runs the common dialog and returns the answer. The UI
// thread is a COM apartment (comInit), so the dialog returns as soon as
// it closes instead of first tearing down an apartment of its own (#86).
func showFileDialog(w *Window, owner win32.HWND, id int, fd FileDialog) FileDialogEvent {
	ev := FileDialogEvent{Window: w, ID: id, Filter: -1}
	var err error
	if fd.Mode == OpenFolder {
		var p string
		p, err = win32.BrowseForFolder(owner, fd.Title)
		if err == nil {
			ev.Paths = []string{p}
		}
	} else {
		cd := win32.FileDialog{Owner: owner, Title: fd.Title, Folder: fd.Folder, Name: fd.Name,
			FilterIndex: fd.Filter, Multiple: fd.Mode == OpenFiles}
		for _, f := range fd.Filters {
			cd.Filters = append(cd.Filters, win32.FileFilter{Name: f.Name, Patterns: f.Patterns})
		}
		if fd.Mode == SaveFile {
			if fd.File != "" {
				if cd.Name == "" {
					cd.Name = filepath.Base(fd.File)
				}
				if cd.Folder == "" {
					cd.Folder = filepath.Dir(fd.File)
				}
			}
			cd.DefaultExt = defaultExt(fd)
			var p string
			p, ev.Filter, err = cd.Save()
			if err == nil {
				ev.Paths = []string{p}
			}
		} else {
			ev.Paths, ev.Filter, err = cd.Open()
		}
	}
	switch {
	case err == win32.ErrCancelled:
		ev.Err, ev.Paths, ev.Filter = ErrDialogCancelled, nil, -1
	case err != nil:
		ev.Err, ev.Paths, ev.Filter = err, nil, -1
	case len(fd.Filters) == 0:
		ev.Filter = -1
	}
	return ev
}

// defaultExt is the extension of the selected filter's first "*.ext"
// pattern, added to a typed name that has none.
func defaultExt(fd FileDialog) string {
	if fd.Filter < 0 || fd.Filter >= len(fd.Filters) {
		return ""
	}
	for _, p := range fd.Filters[fd.Filter].Patterns {
		if ext, ok := strings.CutPrefix(p, "*."); ok && ext != "" && !strings.ContainsAny(ext, "*?[") {
			return ext
		}
	}
	return ""
}
