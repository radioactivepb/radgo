package setup

import (
	"context"
	"errors"
	"os"
	"syscall"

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
		uninstall: func(ctx context.Context, id string) error {
			return install.Uninstall(ctx, id, nil)
		},
		cleanup: func(ctx context.Context, id string) error {
			return errors.Join(notify.Unregister(id), autostart.Disable(ctx, id))
		},
		relaunch: func(inst *install.Installation) error { return install.Relaunch(inst) },
		running:  running,
		window:   &taskDialog{},
		stderr:   os.Stderr,
	}.run(context.Background(), os.Args[1:])
}

// running reports whether the program at path runs: Windows does not
// open the file of a running program for writing.
func running(path string) bool {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err == nil {
		f.Close()
		return false
	}
	return errors.Is(err, syscall.Errno(32)) // ERROR_SHARING_VIOLATION
}
