//go:build windows

package notify

// The COM side of Options.StartOnClick: a local server class whose
// objects are INotificationActivationCallback. Windows calls Activate for
// every click on a toast of the app: in this process when it has
// registered the class, else in the program that the registry names,
// which COM starts and waits for.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	ole32                     = win32.NewDLL("ole32.dll")
	procCoRegisterClassObject = ole32.Proc("CoRegisterClassObject")
	procCoRevokeClassObject   = ole32.Proc("CoRevokeClassObject")
	iidClassFactory           = wincom.MustGUID("{00000001-0000-0000-C000-000000000046}")
	iidActivationCallback     = wincom.MustGUID("{53E31837-6600-4A81-9395-75CFFE746F94}")
	activatorFactory          = &wincom.Interface{IID: iidClassFactory, Methods: []any{onCreateActivator, onLockServer}}
	activatorCallback         = &wincom.Interface{IID: iidActivationCallback, Methods: []any{onActivate}}
)

const (
	clsctxLocalServer = 0x4
	regclsMultipleUse = 1
	hrNoAggregation   = 0x80040110         // CLASS_E_NOAGGREGATION
	hrPointer         = 0x80004003         // E_POINTER
	hrInvalidArg      = 0x80070057         // E_INVALIDARG
	hrOutOfMemory     = 0x8007000E         // E_OUTOFMEMORY
	pictureLife       = 4 * 24 * time.Hour // Windows drops toasts after 3 days
	pictureFolder     = "radlib-notify"
)

// activationHost is what StartOnClick reads from the system; tests
// replace it.
var activationHost = struct {
	executable func() (string, error)
	elevated   func() bool
	command    func(exe string) string
}{
	executable: func() (string, error) {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		// Also gives the long form of a short (8.3) name.
		if p, err := filepath.EvalSymlinks(exe); err == nil {
			exe = p
		}
		tmp := os.TempDir()
		if p, err := filepath.EvalSymlinks(tmp); err == nil {
			tmp = p
		}
		if temporaryProgram(exe, tmp) {
			return "", errTemporary
		}
		return exe, nil
	},
	elevated: privilege.Elevated,
	command:  activationCommand,
}

var errTemporary = errors.New("notify: the program is in a temporary folder")

// prepareActivator brings the registry in line with o.StartOnClick and
// reports whether clicks go through the activator. They do not in a
// program with administrator rights (COM does not start or reach such a
// program through a user's registration) or in a temporary folder; an
// installed copy's registration is left alone then.
func prepareActivator(o *Options) (bool, error) {
	id := o.DesktopEntry
	clsid := wincom.FormatGUID(activatorCLSID(id))
	server := classKey + clsid + `\LocalServer32`
	exe, err := activationHost.executable()
	if err != nil || activationHost.elevated() {
		return false, nil
	}
	cmd := activationHost.command(exe)
	cur, curErr := win32.RegString(win32.HKEY_CURRENT_USER, server, "")
	if !o.StartOnClick {
		// This program had the option on in an earlier version.
		if curErr == nil && strings.EqualFold(cur, cmd) {
			return false, removeActivator(id)
		}
		return false, nil
	}
	if curErr != nil || cur != cmd {
		if err := win32.RegSetString(win32.HKEY_CURRENT_USER, server, "", cmd); err != nil {
			return false, err
		}
	}
	// Last: from here on Windows sends clicks to the class.
	key := aumidKey + id
	if cur, err := win32.RegString(win32.HKEY_CURRENT_USER, key, "CustomActivator"); err != nil || cur != clsid {
		if err := win32.RegSetString(win32.HKEY_CURRENT_USER, key, "CustomActivator", clsid); err != nil {
			return false, err
		}
	}
	return true, nil
}

// removeActivator removes what prepareActivator wrote for the app ID.
func removeActivator(id string) error {
	missing := func(err error) bool {
		return errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) || errors.Is(err, syscall.ERROR_PATH_NOT_FOUND)
	}
	if err := win32.RegDeleteValue(win32.HKEY_CURRENT_USER, aumidKey+id, "CustomActivator"); err != nil && !missing(err) {
		return err
	}
	class := classKey + wincom.FormatGUID(activatorCLSID(id))
	for _, k := range []string{class + `\LocalServer32`, class} {
		if err := deleteClassKey(k); err != nil && !missing(err) {
			return err
		}
	}
	return nil
}

// deleteClassKey removes the default value of a key under
// Software\Classes and then the key, if nothing else is in it. In HKCU,
// Software\Classes is itself a registry link, to
// HKEY_USERS\<SID>_Classes, so the key is opened there:
// RegDeleteKeyNoLink follows no link.
func deleteClassKey(key string) error {
	const hkeyUsers win32.HKEY = 0x80000003
	sub, ok := strings.CutPrefix(key, `Software\Classes\`)
	if !ok || sub == "" {
		return syscall.EINVAL
	}
	u, err := user.Current()
	if err != nil {
		return err
	}
	return win32.RegDeleteKeyNoLink(hkeyUsers, u.Uid+`_Classes\`+sub, []string{""})
}

// serveActivator registers the class for this process. It runs on b.th,
// whose apartment is the multithreaded one, so COM calls the objects on
// its own threads.
func (b *winrt) serveActivator() error {
	if err := procCoRegisterClassObject.Find(); err != nil {
		return err
	}
	f, err := wincom.NewObject(activatorFactory, b)
	if err != nil {
		return err
	}
	defer wincom.Release(f) // COM holds its own reference
	clsid := activatorCLSID(b.appID)
	r, _, _ := procCoRegisterClassObject.Call(uintptr(unsafe.Pointer(&clsid)), f, clsctxLocalServer, regclsMultipleUse,
		uintptr(unsafe.Pointer(&b.classCookie)))
	if hr := win32.HRESULT(int32(uint32(r))); hr < 0 {
		return fmt.Errorf("notify: CoRegisterClassObject: %w", hr)
	}
	b.serving = true
	return nil
}

// revokeActivator undoes serveActivator, on b.th.
func (b *winrt) revokeActivator() {
	if b.serving {
		procCoRevokeClassObject.Call(uintptr(b.classCookie))
		b.serving = false
	}
}

func onCreateActivator(this, outer, riid, ppv uintptr) uintptr {
	if ppv == 0 || riid == 0 {
		return hrPointer
	}
	out := win32.FromLParam[uintptr](ppv)
	*out = 0
	if outer != 0 {
		return hrNoAggregation
	}
	b, _ := wincom.ObjectState(this).(*winrt)
	if b == nil {
		return hrPointer
	}
	obj, err := wincom.NewObject(activatorCallback, b)
	if err != nil {
		return hrOutOfMemory
	}
	defer wincom.Release(obj)
	hr := wincom.Call(obj, wincom.SlotQueryInterface, riid, ppv)
	return uintptr(uint32(hr))
}

func onLockServer(this, lock uintptr) uintptr { return 0 }

// onActivate is INotificationActivationCallback::Activate. Any program of
// the user can call it, so it takes only what a toast of ours can hold.
func onActivate(this, appID, args, data, count uintptr) uintptr {
	b, _ := wincom.ObjectState(this).(*winrt)
	if b == nil {
		return hrPointer
	}
	app, ok1 := boundedString(appID, 256)
	s, ok2 := boundedString(args, maxActivationArgs)
	if !ok1 || !ok2 || app != b.appID {
		return hrInvalidArg
	}
	id, action, ok := parseToastArgs(s)
	if !ok || id == "" || action == "" {
		return hrInvalidArg
	}
	b.clicked(id, action)
	return 0
}

// boundedString reads a NUL-terminated UTF-16 string of at most limit
// units.
func boundedString(p uintptr, limit int) (string, bool) {
	if p == 0 {
		return "", false
	}
	for n := 0; n <= limit; n++ {
		if *win32.FromLParam[uint16](p + uintptr(n)*2) == 0 {
			return syscall.UTF16ToString(unsafe.Slice(win32.FromLParam[uint16](p), n)), true
		}
	}
	return "", false
}

// clicked reports a click that came through the activator: on a toast
// this Notifier tracks as Activated would, on any other (of an earlier
// run, or one that was closed already) as the action alone.
func (b *winrt) clicked(id, action string) {
	b.mu.Lock()
	e, closed := b.live[id], b.closed
	b.mu.Unlock()
	switch {
	case closed:
	case e != nil:
		b.end(e, action, ClosedDismissed, false)
	default:
		b.emit(Event{ID: id, Action: action})
	}
}

// openPictures makes the app's folder for pictures that outlive the
// program, and removes pictures whose toasts Windows has dropped.
func openPictures(appID string) (string, error) {
	base, err := os.UserCacheDir() // %LOCALAPPDATA%
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, pictureFolder, appID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, removePictures(base, appID, time.Now().Add(-pictureLife))
}

// removePictures removes the app's pictures last written before t. It
// works through os.Root, so a link planted in the folder leads nowhere.
func removePictures(base, appID string, t time.Time) error {
	root, err := os.OpenRoot(filepath.Join(base, pictureFolder, appID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	names, _ := d.Readdirnames(-1)
	d.Close()
	for _, n := range names {
		if fi, err := root.Lstat(n); err == nil && fi.Mode().IsRegular() && filepath.Ext(n) == ".png" && fi.ModTime().Before(t) {
			root.Remove(n)
		}
	}
	return nil
}

// removePictureFolder removes the app's pictures and their folders.
func removePictureFolder(appID string) error {
	base, err := os.UserCacheDir()
	if err != nil {
		return nil // no such folder, so no pictures
	}
	if err := removePictures(base, appID, time.Now().Add(time.Hour)); err != nil {
		return err
	}
	os.Remove(filepath.Join(base, pictureFolder, appID)) // if empty
	os.Remove(filepath.Join(base, pictureFolder))        // if no other app uses it
	return nil
}
