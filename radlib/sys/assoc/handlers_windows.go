//go:build windows

package assoc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

type winGUID struct {
	Data1        uint32
	Data2, Data3 uint16
	Data4        [8]byte
}

var (
	winIIDShellItem     = winGUID{0x43826D1E, 0xE718, 0x42EE, [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
	winIIDDataObject    = winGUID{0x0000010E, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	winBHIDDataObject   = winGUID{0xB8C0BD9F, 0xED24, 0x455C, [8]byte{0x83, 0xE6, 0xD5, 0x39, 0x0C, 0x4F, 0xE8, 0xC4}}
	winShell32          = win32.NewDLL("shell32.dll")
	winShlwapi          = win32.NewDLL("shlwapi.dll")
	winOle32            = win32.NewDLL("ole32.dll")
	procSHAssocEnum     = winShell32.Proc("SHAssocEnumHandlers")
	procSHOpenFolderSel = winShell32.Proc("SHOpenFolderAndSelectItems")
	procILCreateFromPth = winShell32.Proc("ILCreateFromPathW")
	procILFree          = winShell32.Proc("ILFree")
	procSHCreateItem    = winShell32.Proc("SHCreateItemFromParsingName")
	procAssocQueryStr   = winShlwapi.Proc("AssocQueryStringW")
	procCoTaskMemFree   = winOle32.Proc("CoTaskMemFree")
)

const (
	winAssocFilterNone        = 0
	winAssocFilterRecommended = 1
	winAssocStrExecutable     = 2

	// IUnknown, IEnumAssocHandlers, IAssocHandler and IShellItem vtable
	// slots.
	winRelease         = 2
	winNext            = 3
	winGetName         = 3
	winGetUIName       = 4
	winGetIconLocation = 5
	winInvoke          = 8
	winBindToHandler   = 3
)

// winPtr turns an address into a pointer through memory so vet's
// unsafeptr check is satisfied (as sys/win32 does).
func winPtr(addr uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&addr)) }

// winCOMCall calls method number m of the COM object obj.
//
//go:uintptrescapes
func winCOMCall(obj uintptr, m int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(winPtr(obj))
	fn := *(*uintptr)(winPtr(vtbl + uintptr(m)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

func winHR(what string, hr uintptr) error {
	if h := win32.HRESULT(int32(uint32(hr))); h.Failed() {
		return fmt.Errorf("assoc: %s: %w", what, h)
	}
	return nil
}

// winCoString reads and frees a string the callee allocated with
// CoTaskMemAlloc.
func winCoString(p uintptr) string {
	if p == 0 {
		return ""
	}
	s := win32.UTF16PtrToString((*uint16)(winPtr(p)))
	procCoTaskMemFree.Call(p)
	return s
}

// winWithCOM runs f on a locked thread with COM initialized as a
// single-threaded apartment, as the shell's objects want.
func winWithCOM(f func() error) error {
	for _, p := range []*win32.Proc{procSHAssocEnum, procCoTaskMemFree} {
		if err := p.Find(); err != nil {
			return ErrUnsupported
		}
	}
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := win32.CoInitializeEx(win32.COINIT_APARTMENTTHREADED | win32.COINIT_DISABLE_OLE1DDE); err != nil {
			done <- fmt.Errorf("assoc: CoInitializeEx: %w", err)
			return
		}
		defer win32.CoUninitialize()
		done <- f()
	}()
	return <-done
}

// winExtension returns the file extension Windows registers for a MIME
// type: the MIME database's Extension value, else the first one Go's
// mime package knows.
func winExtension(m string) string {
	base, _, _ := strings.Cut(m, ";")
	base = strings.ToLower(strings.TrimSpace(base))
	if e, err := win32.RegString(win32.HKEY_CLASSES_ROOT, `MIME\Database\Content Type\`+base, "Extension"); err == nil && strings.HasPrefix(e, ".") {
		return e
	}
	if exts, _ := mime.ExtensionsByType(base); len(exts) > 0 {
		return exts[0]
	}
	return ""
}

// winAssocHandler is one IAssocHandler, with its strings read.
type winAssocHandler struct {
	obj       uintptr
	name, ui  string
	icon      string
	iconOK    bool
	iconIndex int32
}

// winEnumHandlers lists the handlers of an extension, calling f for
// each until f returns false. f must not keep obj past its return.
func winEnumHandlers(ext string, filter int, f func(h *winAssocHandler) bool) error {
	p, err := syscall.UTF16FromString(ext)
	if err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	var enum uintptr
	r, _, _ := procSHAssocEnum.Call(uintptr(unsafe.Pointer(&p[0])), uintptr(filter), uintptr(unsafe.Pointer(&enum)))
	runtime.KeepAlive(p)
	if err := winHR("SHAssocEnumHandlers "+ext, r); err != nil {
		return err
	}
	if enum == 0 {
		return nil
	}
	defer winCOMCall(enum, winRelease)
	for range maxHandlers * 4 {
		var obj uintptr
		var got uint32
		hr := winCOMCall(enum, winNext, 1, uintptr(unsafe.Pointer(&obj)), uintptr(unsafe.Pointer(&got)))
		if hr != 0 || got == 0 || obj == 0 {
			return nil // S_FALSE: no more
		}
		h := &winAssocHandler{obj: obj}
		var s uintptr
		if winCOMCall(obj, winGetName, uintptr(unsafe.Pointer(&s))) == 0 {
			h.name = winCoString(s)
		}
		s = 0
		if winCOMCall(obj, winGetUIName, uintptr(unsafe.Pointer(&s))) == 0 {
			h.ui = winCoString(s)
		}
		s = 0
		if winCOMCall(obj, winGetIconLocation, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&h.iconIndex))) == 0 {
			h.icon, h.iconOK = winCoString(s), true
		}
		more := f(h)
		winCOMCall(obj, winRelease)
		if !more {
			return nil
		}
	}
	return nil
}

// winDefaultExe returns the program that opens ext by default.
func winDefaultExe(ext string) string {
	if procAssocQueryStr.Find() != nil {
		return ""
	}
	p, err := syscall.UTF16FromString(ext)
	if err != nil {
		return ""
	}
	verb := []uint16{'o', 'p', 'e', 'n', 0}
	buf := make([]uint16, 4096)
	n := uint32(len(buf))
	r, _, _ := procAssocQueryStr.Call(0, winAssocStrExecutable, uintptr(unsafe.Pointer(&p[0])), uintptr(unsafe.Pointer(&verb[0])),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	runtime.KeepAlive(p)
	runtime.KeepAlive(verb)
	if r != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

func winHandlers(ext string) ([]Handler, error) {
	if ext == "" || ext == "." {
		return nil, nil
	}
	def := winDefaultExe(ext)
	var out []Handler
	err := winWithCOM(func() error {
		return winEnumHandlers(ext, winAssocFilterRecommended, func(h *winAssocHandler) bool {
			if h.name == "" || slices.ContainsFunc(out, func(o Handler) bool { return strings.EqualFold(o.ID, h.name) }) {
				return true
			}
			x := Handler{ID: h.name, Name: h.ui, Default: def != "" && strings.EqualFold(h.name, def), key: ext}
			if x.Name == "" {
				x.Name = strings.TrimSuffix(filepath.Base(h.name), filepath.Ext(h.name))
			}
			if h.iconOK && h.icon != "" {
				x.Icon = fmt.Sprintf("%s,%d", h.icon, h.iconIndex)
			}
			out = append(out, x)
			return len(out) < maxHandlers
		})
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b Handler) int {
		if a.Default != b.Default {
			if a.Default {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// Handlers returns the programs that can open files of the MIME type
// ("image/png"), the default first and the rest by name. On Windows the
// type is turned into its registered extension and the shell lists the
// recommended handlers for it (SHAssocEnumHandlers, as Explorer's "Open
// with" submenu does). URL schemes ("x-scheme-handler/https") are not
// supported on Windows and return ErrUnsupported. The list is empty when
// nothing handles the type or Windows knows no extension for it.
func Handlers(m string) ([]Handler, error) {
	if err := checkMIME(m); err != nil {
		return nil, err
	}
	if strings.HasPrefix(strings.ToLower(m), "x-scheme-handler/") {
		return nil, ErrUnsupported
	}
	return winHandlers(winExtension(m))
}

// HandlersForFile returns the programs that can open the file at path,
// the default first. On Windows they are the recommended handlers for
// the file's extension; a file without an extension, or a folder, has
// none.
func HandlersForFile(path string) ([]Handler, error) {
	return winHandlers(strings.ToLower(filepath.Ext(path)))
}

// OpenWith opens the files with the handler, as choosing it in an "Open
// with" menu does. Relative paths are made absolute. It returns once the
// shell has handed the files to the program; ctx is checked before each.
//
// On Windows h.ID is the shell's name for the handler, as Handlers
// returns it, and each file is passed by itself through the handler's
// IAssocHandler.Invoke; URLs other than file: URLs are refused. When
// the extension has no handler with the ID, the error wraps
// fs.ErrNotExist.
func OpenWith(ctx context.Context, h Handler, targets ...string) error {
	if len(targets) == 0 {
		return errors.New("assoc: open with: no targets")
	}
	if h.ID == "" {
		return errors.New("assoc: open with: empty handler ID")
	}
	paths := make([]string, 0, len(targets))
	for _, t := range targets {
		if t == "" || strings.ContainsRune(t, 0) {
			return fmt.Errorf("assoc: open with: invalid target %q", t)
		}
		if u, err := url.Parse(t); err == nil && len(u.Scheme) > 1 && !filepath.IsAbs(t) {
			if !strings.EqualFold(u.Scheme, "file") {
				return fmt.Errorf("assoc: open with: %s URLs are not supported on Windows", u.Scheme)
			}
			t, _ = fileURLPath(u, "windows")
		}
		abs, err := filepath.Abs(t)
		if err != nil {
			return fmt.Errorf("assoc: open with: %w", err)
		}
		paths = append(paths, abs)
	}
	if err := procSHCreateItem.Find(); err != nil {
		return ErrUnsupported
	}
	return winWithCOM(func() error {
		for _, p := range paths {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("assoc: %w", err)
			}
			ext := h.key
			if ext == "" {
				ext = strings.ToLower(filepath.Ext(p))
			}
			if err := winOpenWith(h.ID, ext, p); err != nil {
				return err
			}
		}
		return nil
	})
}

// winOpenWith opens path with the handler named id among ext's handlers.
func winOpenWith(id, ext, path string) error {
	data, err := winDataObject(path)
	if err != nil {
		return err
	}
	defer winCOMCall(data, winRelease)
	var invokeErr error
	found := false
	err = winEnumHandlers(ext, winAssocFilterNone, func(h *winAssocHandler) bool {
		if !strings.EqualFold(h.name, id) {
			return true
		}
		found = true
		invokeErr = winHR("open with "+id, winCOMCall(h.obj, winInvoke, data))
		return false
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("assoc: open with %q: not a handler of %s files: %w", id, ext, errNoHandler)
	}
	return invokeErr
}

// winDataObject returns an IDataObject for a file, as the shell passes
// a selection to a handler.
func winDataObject(path string) (uintptr, error) {
	p, err := syscall.UTF16FromString(path)
	if err != nil {
		return 0, fmt.Errorf("assoc: %w", err)
	}
	var item uintptr
	r, _, _ := procSHCreateItem.Call(uintptr(unsafe.Pointer(&p[0])), 0, uintptr(unsafe.Pointer(&winIIDShellItem)), uintptr(unsafe.Pointer(&item)))
	runtime.KeepAlive(p)
	if err := winHR("SHCreateItemFromParsingName "+path, r); err != nil {
		return 0, err
	}
	defer winCOMCall(item, winRelease)
	var data uintptr
	hr := winCOMCall(item, winBindToHandler, 0, uintptr(unsafe.Pointer(&winBHIDDataObject)), uintptr(unsafe.Pointer(&winIIDDataObject)), uintptr(unsafe.Pointer(&data)))
	if err := winHR("BindToHandler "+path, hr); err != nil {
		return 0, err
	}
	return data, nil
}

// Reveal shows the files or folders selected in the file manager, as a
// "Show in folder" command does. Each path must exist; relative paths
// are made absolute. ctx is checked before each folder is opened.
//
// On Windows it opens an Explorer window for each folder holding paths,
// with them selected (SHOpenFolderAndSelectItems).
func Reveal(ctx context.Context, paths ...string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	abs, err := revealPaths(paths)
	if err != nil {
		return err
	}
	for _, p := range []*win32.Proc{procSHOpenFolderSel, procILCreateFromPth, procILFree} {
		if err := p.Find(); err != nil {
			return ErrUnsupported
		}
	}
	// Group by folder, keeping the order of first appearance.
	var dirs []string
	groups := map[string][]string{}
	for _, p := range abs {
		d := strings.ToLower(filepath.Dir(p))
		if _, ok := groups[d]; !ok {
			dirs = append(dirs, d)
		}
		groups[d] = append(groups[d], p)
	}
	return winWithCOM(func() error {
		for _, d := range dirs {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("assoc: %w", err)
			}
			items := groups[d]
			if err := winRevealIn(filepath.Dir(items[0]), items); err != nil {
				return err
			}
		}
		return nil
	})
}

func winPIDL(path string) (uintptr, error) {
	p, err := syscall.UTF16FromString(path)
	if err != nil {
		return 0, fmt.Errorf("assoc: %w", err)
	}
	r, _, _ := procILCreateFromPth.Call(uintptr(unsafe.Pointer(&p[0])))
	runtime.KeepAlive(p)
	if r == 0 {
		return 0, fmt.Errorf("assoc: reveal: no shell item for %s", path)
	}
	return r, nil
}

func winRevealIn(dir string, items []string) error {
	folder, err := winPIDL(dir)
	if err != nil {
		return err
	}
	defer procILFree.Call(folder)
	kids := make([]uintptr, 0, len(items))
	defer func() {
		for _, k := range kids {
			procILFree.Call(k)
		}
	}()
	for _, it := range items {
		k, err := winPIDL(it)
		if err != nil {
			return err
		}
		kids = append(kids, k)
	}
	r, _, _ := procSHOpenFolderSel.Call(folder, uintptr(len(kids)), uintptr(unsafe.Pointer(&kids[0])), 0)
	runtime.KeepAlive(kids)
	return winHR("reveal "+dir, r)
}
