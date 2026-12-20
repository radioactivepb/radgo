//go:build windows

package recent

import (
	"context"
	"fmt"
	"io/fs"
	"runtime"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// shardPathW tells SHAddToRecentDocs that its argument is a UTF-16 path.
const shardPathW = 3

var procSHAddToRecentDocs = win32.NewDLL("shell32.dll").Proc("SHAddToRecentDocs")

func addDesktop(ctx context.Context, abs string, _ fs.FileInfo, _ *Options) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("recent: %w", err)
	}
	if err := procSHAddToRecentDocs.Find(); err != nil {
		return fmt.Errorf("recent: %w", err)
	}
	p, err := syscall.UTF16PtrFromString(abs)
	if err != nil {
		return fmt.Errorf("recent: %s: %w", abs, err)
	}
	// SHAddToRecentDocs returns nothing: there is no failure to report.
	procSHAddToRecentDocs.Call(shardPathW, uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
	return nil
}

func listDesktop(context.Context) ([]Item, error) { return nil, ErrUnsupported }
