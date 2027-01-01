package setup

import (
	"context"
	"errors"
	"fmt"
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
	"git.radon.win/radon/radgo/radlib/sys/elevate"
	"git.radon.win/radon/radgo/radlib/sys/notify"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var procSetDefaultDllDirectories = win32.NewDLL("kernel32.dll").Proc("SetDefaultDllDirectories")

// Main runs the setup program and exits with one of the codes in the
// package doc.
//
// Experimental: new in 0.4.
func Main() {
	safeDLLs()
	os.Exit(run())
}

// MainAllUsers is Main for a setup program for all users. payload is what
// it installs, as app/build packs it, which the program embeds.
//
// Experimental: new in 1.3.
func MainAllUsers(payload string) {
	refuseRedirection()
	safeDLLs()
	h := allUsersHost("", "")
	name := ""
	h.payload = func() (*setuppack.Payload, error) {
		p, err := setuppack.OpenZip(strings.NewReader(payload), int64(len(payload)))
		if err == nil {
			name = p.Manifest.Name
		}
		return p, err
	}
	h.find = func(id string) (*install.Installation, error) { return install.FindAllUsers(id, name) }
	h.uninstall = func(ctx context.Context, id string, first func(context.Context) error) error {
		return install.UninstallAllUsers(ctx, id, name, &install.UninstallOptions{OnUninstall: first})
	}
	os.Exit(h.run(context.Background(), os.Args[1:]))
}

// MainAllUsersUninstall is the uninstall.exe of a program that
// MainAllUsers installed. id and name are that program's App.ID and
// App.Name.
//
// Experimental: new in 1.3.
func MainAllUsersUninstall(id, name string) {
	refuseRedirection()
	safeDLLs()
	os.Exit(allUsersHost(id, name).run(context.Background(), os.Args[1:]))
}

// allUsersHost is what MainAllUsers and MainAllUsersUninstall share.
func allUsersHost(id, name string) host {
	godebug := os.Getenv("GODEBUG") // the runtime has read it already
	return host{
		elevated: elevate.IsElevated,
		find:     func(id string) (*install.Installation, error) { return install.FindAllUsers(id, name) },
		install:  install.InstallAllUsers,
		uninstall: func(ctx context.Context, id string, first func(context.Context) error) error {
			return install.UninstallAllUsers(ctx, id, name, &install.UninstallOptions{OnUninstall: first})
		},
		cleanup: func(context.Context, string) error { return nil }, // of which user?
		running: running,
		version: fileVersion,
		window:  &taskDialog{},
		stderr:  os.Stderr,
		allUsers: &allUsers{
			id:       id,
			resetEnv: privilege.ResetEnv,
			prepare: func() error {
				if godebug != "" {
					return errors.New("the environment variable GODEBUG is set")
				}
				return privilege.OwnAsAdministrators()
			},
			inPlace: func() error { return inPlace(name) },
		},
	}
}

// inPlace checks that this program is Program Files\<name>\uninstall.exe
// and that only administrators can change it. Anybody can make a copy of
// it elsewhere, with a record beside it that names what they like, and ask
// an administrator to start that.
func inPlace(name string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	pf, err := win32.SHGetKnownFolderPath(&win32.FOLDERID_ProgramFiles, win32.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return err
	}
	if want := filepath.Join(pf, name, "uninstall.exe"); !strings.EqualFold(exe, want) {
		return fmt.Errorf("%s is not %s", exe, want)
	}
	return elevate.CheckPath(exe)
}

var procRtlGetCurrentPeb = win32.NewDLL("ntdll.dll").Proc("RtlGetCurrentPeb")

// refuseRedirection ends the process when it was started beside a folder or
// file "<program>.local". Windows then takes the DLLs in there for its own,
// comctl32.dll among them, whatever SetDefaultDllDirectories says, and
// whoever asks for the administrator's password owns the folder that a
// setup program lies in. Windows Server 2025 does that only to programs
// without a manifest, which this one has; whether every older Windows holds
// to it is not known. It asks how the process was started and does not
// look for the folder, which could be gone again. There is no window: it
// would load those DLLs.
func refuseRedirection() {
	const (
		processParameters = unsafe.Sizeof(uintptr(0)) * 4 // in the PEB
		flags             = 8                             // in the parameters
		redirectionLocal  = 0x1000                        // RTL_USER_PROC_DLL_REDIRECTION_LOCAL
	)
	why := "Windows does not say how it was started"
	if procRtlGetCurrentPeb.Find() == nil {
		peb, _, _ := procRtlGetCurrentPeb.Call()
		params := *(*unsafe.Pointer)(unsafe.Add(*(*unsafe.Pointer)(unsafe.Pointer(&peb)), processParameters))
		if *(*uint32)(unsafe.Add(params, flags))&redirectionLocal == 0 {
			return
		}
		why = "something named like it, with .local at the end, lies beside it and would change which libraries it loads"
	}
	fmt.Fprintln(os.Stderr, "Setup cannot start safely: "+why)
	os.Exit(exitFailed)
}

func safeDLLs() {
	// First of all: a setup program runs from the Downloads folder, where
	// a web page can have put a DLL with a system DLL's name. radlib
	// loads its DLLs from System32 by itself; this also covers those that
	// Windows' own libraries load by name later.
	const loadLibrarySearchSystem32 = 0x800
	if r, _, err := procSetDefaultDllDirectories.Call(loadLibrarySearchSystem32); r == 0 {
		win32.MessageBox(0, "Setup cannot start safely: "+err.Error(), "Setup", 0x10) // MB_ICONERROR
		os.Exit(exitFailed)
	}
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
// that an update moved aside to ".<name>.old-<hex>" or
// ".<name>.admin-old-<hex>" beside it. A virus
// scanner may hold a file for a moment, so it looks again for a while.
func running(path string) bool {
	paths := []string{path}
	ents, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range ents {
		n, ok := strings.CutPrefix(e.Name(), "."+filepath.Base(path)+".")
		if ok && (strings.HasPrefix(n, "old-") || strings.HasPrefix(n, "admin-old-")) && e.Type().IsRegular() {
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
