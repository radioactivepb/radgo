//go:build windows

package install

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	clsidShellLink    = wincom.MustGUID("{00021401-0000-0000-C000-000000000046}")
	iidIShellLinkW    = wincom.MustGUID("{000214F9-0000-0000-C000-000000000046}")
	iidIPersistFile   = wincom.MustGUID("{0000010b-0000-0000-C000-000000000046}")
	iidIPropertyStore = wincom.MustGUID("{886d8eeb-8cf2-4446-8d02-cdba1dbdcf99}")
	// PKEY_AppUserModel_ID: the shortcut's AUMID, which ties the Start
	// Menu entry to the app's windows and to sys/notify's toasts.
	pkeyAppUserModelID = propertyKey{fmtid: wincom.MustGUID("{9F4C2855-9F79-4B39-A8D0-E1D42DE1D5F3}"), pid: 5}
)

// IShellLinkW, IPersistFile and IPropertyStore vtable slots.
const (
	slGetPath             = 3
	slSetDescription      = 7
	slSetWorkingDirectory = 9
	slGetArguments        = 10
	slSetArguments        = 11
	slSetIconLocation     = 17
	slSetPath             = 20

	pfLoad = 5
	pfSave = 6

	psGetValue = 5
	psSetValue = 6
	psCommit   = 7

	vtLPWSTR = 31
)

type propertyKey struct {
	fmtid wincom.GUID
	pid   uint32
}

// propVariant is PROPVARIANT holding a pointer: 16 bytes on 32-bit
// Windows, 24 on 64-bit.
type propVariant struct {
	vt  uint16
	_   [3]uint16
	ptr uintptr
	_   uintptr
}

// withShellLink runs f on a COM thread with a new ShellLink object.
func withShellLink(f func(link uintptr) error) error {
	t, err := wincom.StartThread(false)
	if err != nil {
		return err
	}
	defer t.Close()
	return t.Run(context.Background(), func() error {
		link, err := wincom.CoCreateInstance(&clsidShellLink, &iidIShellLinkW)
		if err != nil {
			return fmt.Errorf("ShellLink: %w", err)
		}
		defer wincom.Release(link)
		return f(link)
	})
}

func hr(what string, h win32.HRESULT) error {
	if h < 0 {
		return fmt.Errorf("%s: %w", what, h)
	}
	return nil
}

// shellLink makes a .lnk file through the shell's own IShellLinkW and
// returns its bytes. The shell writes it into a temporary folder, which
// is removed.
func shellLink(s shortcut) ([]byte, error) {
	strs := []string{s.Target, s.Args, s.Dir, s.Icon, s.Description, s.AUMID}
	var u [6]*uint16
	for i, str := range strs {
		p, err := syscall.UTF16PtrFromString(str)
		if err != nil {
			return nil, err
		}
		u[i] = p
	}
	tmpDir, err := os.MkdirTemp("", "radlib-install-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	file := filepath.Join(tmpDir, "shortcut.lnk")
	fp, err := syscall.UTF16PtrFromString(file)
	if err != nil {
		return nil, err
	}
	err = withShellLink(func(link uintptr) error {
		if err := hr("SetPath", wincom.Call(link, slSetPath, uintptr(unsafe.Pointer(u[0])))); err != nil {
			return err
		}
		if err := hr("SetArguments", wincom.Call(link, slSetArguments, uintptr(unsafe.Pointer(u[1])))); err != nil {
			return err
		}
		if err := hr("SetWorkingDirectory", wincom.Call(link, slSetWorkingDirectory, uintptr(unsafe.Pointer(u[2])))); err != nil {
			return err
		}
		if s.Icon != "" {
			if err := hr("SetIconLocation", wincom.Call(link, slSetIconLocation, uintptr(unsafe.Pointer(u[3])), 0)); err != nil {
				return err
			}
		}
		if err := hr("SetDescription", wincom.Call(link, slSetDescription, uintptr(unsafe.Pointer(u[4])))); err != nil {
			return err
		}
		if s.AUMID != "" {
			ps, err := wincom.QueryInterface(link, &iidIPropertyStore)
			if err != nil {
				return fmt.Errorf("IPropertyStore: %w", err)
			}
			defer wincom.Release(ps)
			pv := &propVariant{vt: vtLPWSTR, ptr: uintptr(unsafe.Pointer(u[5]))}
			if err := hr("SetValue", wincom.Call(ps, psSetValue, uintptr(unsafe.Pointer(&pkeyAppUserModelID)), uintptr(unsafe.Pointer(pv)))); err != nil {
				return err
			}
			if err := hr("Commit", wincom.Call(ps, psCommit)); err != nil {
				return err
			}
		}
		pf, err := wincom.QueryInterface(link, &iidIPersistFile)
		if err != nil {
			return fmt.Errorf("IPersistFile: %w", err)
		}
		defer wincom.Release(pf)
		return hr("Save", wincom.Call(pf, pfSave, uintptr(unsafe.Pointer(fp)), 1))
	})
	if err != nil {
		return nil, err
	}
	return os.ReadFile(file)
}
