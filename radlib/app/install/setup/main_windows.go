package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/app/install"
	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/internal/setuppack"
	"git.radon.win/radon/radgo/radlib/sys/autostart"
	"git.radon.win/radon/radgo/radlib/sys/notify"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var procSetDefaultDllDirectories = win32.NewDLL("kernel32.dll").Proc("SetDefaultDllDirectories")

// Main runs the setup program and exits with one of the codes in the
// package doc.
//
// Experimental: new in 0.4.
func Main() {
	// First of all: a setup program runs from the Downloads folder, where
	// a web page can have put a DLL with a system DLL's name. radlib
	// loads its DLLs from System32 by itself; this also covers those that
	// Windows' own libraries load by name later.
	const loadLibrarySearchSystem32 = 0x800
	if r, _, err := procSetDefaultDllDirectories.Call(loadLibrarySearchSystem32); r == 0 {
		win32.MessageBox(0, "Setup cannot start safely: "+err.Error(), "Setup", 0x10) // MB_ICONERROR
		os.Exit(exitFailed)
	}
	os.Exit(run())
}

func run() int {
	var self *os.File
	defer func() {
		if self != nil {
			self.Close()
		}
	}()
	return host{
		elevated: privilege.Elevated,
		always:   alwaysElevated,
		payload: func() (*setuppack.Payload, error) {
			p, err := os.Executable()
			if err != nil {
				return nil, err
			}
			if self, err = os.Open(p); err != nil {
				return nil, err
			}
			return openPayload(self)
		},
		find:    install.Find,
		install: install.Install,
		uninstall: func(ctx context.Context, id string, first func(context.Context) error) error {
			return install.Uninstall(ctx, id, &install.UninstallOptions{OnUninstall: first})
		},
		cleanup: func(ctx context.Context, id string) error {
			return errors.Join(notify.Unregister(id), autostart.Disable(ctx, id))
		},
		relaunch: func(inst *install.Installation) error { return install.Relaunch(inst) },
		running:  running,
		version:  fileVersion,
		window:   &taskDialog{},
		stderr:   os.Stderr,
	}.run(context.Background(), os.Args[1:])
}

// running reports whether the program at path runs, or an older version
// that an update moved aside to ".<name>.old-<hex>" beside it. A virus
// scanner may hold a file for a moment, so it looks again for a while.
func running(path string) bool {
	paths := []string{path}
	ents, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "."+filepath.Base(path)+".old-") && e.Type().IsRegular() {
			paths = append(paths, filepath.Join(filepath.Dir(path), e.Name()))
		}
	}
	for try := 0; ; try++ {
		if !slices.ContainsFunc(paths, inUse) {
			return false
		}
		if try == 10 {
			return true
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// inUse: Windows does not open the file of a running program for
// writing.
func inUse(path string) bool {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err == nil {
		f.Close()
		return false
	}
	return errors.Is(err, syscall.Errno(32)) // ERROR_SHARING_VIOLATION
}

// alwaysElevated reports whether the account has no token without
// administrator rights.
func alwaysElevated() bool {
	const tokenElevationType, typeDefault = 18, 1
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer t.Close()
	var typ, n uint32
	err = syscall.GetTokenInformation(t, tokenElevationType, (*byte)(unsafe.Pointer(&typ)), uint32(unsafe.Sizeof(typ)), &n)
	return err == nil && typ == typeDefault
}

var (
	versionDLL                  = win32.NewDLL("version.dll")
	procGetFileVersionInfoSizeW = versionDLL.Proc("GetFileVersionInfoSizeW")
	procGetFileVersionInfoW     = versionDLL.Proc("GetFileVersionInfoW")
	procVerQueryValueW          = versionDLL.Proc("VerQueryValueW")
)

// fileVersion is the ProductVersion of the program at path, which
// app/build writes in American English and Unicode, or "".
func fileVersion(path string) string {
	if procGetFileVersionInfoSizeW.Find() != nil || procGetFileVersionInfoW.Find() != nil || procVerQueryValueW.Find() != nil {
		return ""
	}
	n, _, _ := procGetFileVersionInfoSizeW.Call(uintptr(unsafe.Pointer(win32.UTF16Ptr(path))), 0)
	if n == 0 || n > 1<<20 {
		return ""
	}
	b := make([]byte, n)
	if r, _, _ := procGetFileVersionInfoW.Call(uintptr(unsafe.Pointer(win32.UTF16Ptr(path))), 0, n, uintptr(unsafe.Pointer(&b[0]))); r == 0 {
		return ""
	}
	var at *uint16 // into b
	var chars uint32
	r, _, _ := procVerQueryValueW.Call(uintptr(unsafe.Pointer(&b[0])),
		uintptr(unsafe.Pointer(win32.UTF16Ptr(`\StringFileInfo\040904B0\ProductVersion`))),
		uintptr(unsafe.Pointer(&at)), uintptr(unsafe.Pointer(&chars)))
	if r == 0 || at == nil || chars == 0 || chars > 256 {
		return ""
	}
	v := syscall.UTF16ToString(unsafe.Slice(at, chars))
	runtime.KeepAlive(b)
	return v
}
