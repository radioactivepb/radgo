//go:build windows

package win32

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

var (
	procGetOpenFileNameW     = comdlg32.Proc("GetOpenFileNameW")
	procGetSaveFileNameW     = comdlg32.Proc("GetSaveFileNameW")
	procCommDlgExtendedError = comdlg32.Proc("CommDlgExtendedError")
	procSHBrowseForFolderW   = shell32.Proc("SHBrowseForFolderW")
	procSHGetPathFromIDListW = shell32.Proc("SHGetPathFromIDListW")
	procCoTaskMemFree        = ole32.Proc("CoTaskMemFree")
	procCoInitializeEx       = ole32.Proc("CoInitializeEx")
	procCoUninitialize       = ole32.Proc("CoUninitialize")
)

// ErrCancelled is returned when the user closes a dialog without
// choosing.
var ErrCancelled = errors.New("win32: dialog cancelled")

// FileFilter is one entry of a file dialog's type list.
type FileFilter struct {
	Name     string   // "Images"
	Patterns []string // "*.png", "*.jpg"
}

// FileDialog describes a common file dialog. Its methods block until the
// user answers, running a modal loop that keeps the owner's messages
// flowing.
type FileDialog struct {
	Owner       HWND
	Title       string
	Filters     []FileFilter
	FilterIndex int    // 0-based filter selected at first
	Folder      string // folder to start in
	Name        string // suggested file name
	DefaultExt  string // appended to a typed name without one ("ctd")
	Multiple    bool   // Open only: allow several files
}

// DefaultMaxDialogPaths bounds the text a multiple-selection Open dialog
// can return, in UTF-16 units.
const DefaultMaxDialogPaths = 1 << 16

func (d *FileDialog) ofn(buf []uint16) *OpenFileName {
	o := &OpenFileName{StructSize: sizeofOpenFileName, Owner: d.Owner,
		File: &buf[0], MaxFile: uint32(len(buf)),
		Flags: OFN_EXPLORER | OFN_NOCHANGEDIR | OFN_HIDEREADONLY}
	if d.Title != "" {
		o.Title = UTF16Ptr(d.Title)
	}
	if d.Folder != "" {
		o.InitialDir = UTF16Ptr(d.Folder)
	}
	if d.DefaultExt != "" {
		o.DefExt = UTF16Ptr(strings.TrimPrefix(d.DefaultExt, "."))
	}
	if len(d.Filters) > 0 {
		var f []uint16
		for _, ft := range d.Filters {
			f = append(f, utf16Bytes(ft.Name)...)
			f = append(f, utf16Bytes(strings.Join(ft.Patterns, ";"))...)
		}
		f = append(f, 0)
		o.Filter = &f[0]
		o.FilterIndex = uint32(d.FilterIndex + 1)
	}
	if d.Name != "" {
		copy(buf[:len(buf)-1], utf16Bytes(d.Name))
	}
	return o
}

func (d *FileDialog) run(p *Proc, o *OpenFileName) error {
	if err := p.Find(); err != nil {
		return err
	}
	r, _, _ := p.Call(uintptr(unsafe.Pointer(o)))
	if r != 0 {
		return nil
	}
	code, _, _ := procCommDlgExtendedError.Call()
	if code == 0 {
		return ErrCancelled
	}
	return &DialogError{Code: uint32(code)}
}

// DialogError is a common dialog failure (CommDlgExtendedError).
type DialogError struct{ Code uint32 }

// Error returns the CommDlgExtendedError code in hexadecimal.
func (e *DialogError) Error() string {
	return "win32: file dialog failed: " + HRESULT(int32(e.Code)).Error()[len("win32: HRESULT "):]
}

// Open shows the Open dialog and returns the chosen files and the
// 0-based filter that was selected. It returns ErrCancelled when the
// user cancels.
func (d *FileDialog) Open() (paths []string, filter int, err error) {
	n := MAX_PATH * 4
	if d.Multiple {
		n = DefaultMaxDialogPaths
	}
	buf := make([]uint16, n)
	o := d.ofn(buf)
	o.Flags |= OFN_FILEMUSTEXIST | OFN_PATHMUSTEXIST
	if d.Multiple {
		o.Flags |= OFN_ALLOWMULTISELECT
	}
	if err := d.run(procGetOpenFileNameW, o); err != nil {
		return nil, -1, err
	}
	// Multiple selection: folder NUL name NUL name NUL NUL; one file: path NUL.
	var parts []string
	start := 0
	for i, c := range buf {
		if c == 0 {
			if i == start {
				break
			}
			parts = append(parts, syscall.UTF16ToString(buf[start:i]))
			start = i + 1
		}
	}
	if len(parts) > 1 {
		for _, name := range parts[1:] {
			paths = append(paths, filepath.Join(parts[0], name))
		}
	} else {
		paths = parts
	}
	return paths, int(o.FilterIndex) - 1, nil
}

// Save shows the Save dialog, which asks before replacing a file, and
// returns the chosen path and the 0-based filter that was selected.
func (d *FileDialog) Save() (path string, filter int, err error) {
	buf := make([]uint16, MAX_PATH*4)
	o := d.ofn(buf)
	o.Flags |= OFN_OVERWRITEPROMPT | OFN_PATHMUSTEXIST
	if err := d.run(procGetSaveFileNameW, o); err != nil {
		return "", -1, err
	}
	return syscall.UTF16ToString(buf), int(o.FilterIndex) - 1, nil
}

// BrowseForFolder shows the folder picker and returns the chosen folder.
// Call it from the goroutine that runs the owner's message loop.
func BrowseForFolder(owner HWND, title string) (string, error) {
	if err := procSHBrowseForFolderW.Find(); err != nil {
		return "", err
	}
	// The new-style dialog needs COM on this thread (apartment threaded).
	// Stay on one OS thread from CoInitializeEx to the dialog's end, and
	// balance a successful CoInitializeEx (S_OK, or S_FALSE when already
	// initialised), so a goroutine that was not locked does not hand a
	// thread with a COM apartment back to the scheduler.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := procCoInitializeEx.Call(0, 0x2|0x4); int32(hr) >= 0 { // COINIT_APARTMENTTHREADED | COINIT_DISABLE_OLE1DDE
		defer procCoUninitialize.Call()
	}
	name := make([]uint16, MAX_PATH)
	bi := BrowseInfo{Owner: owner, DisplayName: &name[0], Flags: BIF_RETURNONLYFSDIRS | BIF_USENEWUI}
	if title != "" {
		bi.Title = UTF16Ptr(title)
	}
	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", ErrCancelled
	}
	defer procCoTaskMemFree.Call(pidl)
	path := make([]uint16, MAX_PATH*4)
	r, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&path[0])))
	if r == 0 {
		return "", errors.New("win32: the chosen folder has no file system path")
	}
	return syscall.UTF16ToString(path), nil
}
