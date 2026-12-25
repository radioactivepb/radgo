package msix

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	kernel32 = win32.NewDLL("kernel32.dll")

	procGetCurrentPackageFamilyName = kernel32.Proc("GetCurrentPackageFamilyName")
	procGetPackagesByPackageFamily  = kernel32.Proc("GetPackagesByPackageFamily")
	procGetFinalPathNameByHandleW   = kernel32.Proc("GetFinalPathNameByHandleW")
)

const (
	errorSuccess            = 0
	errorInsufficientBuffer = 122
)

func packageIdentity() (string, bool) {
	if procGetCurrentPackageFamilyName.Find() != nil {
		return "", false
	}
	var buf [128]uint16 // a family name has at most 64 characters
	n := uint32(len(buf))
	r, _, _ := procGetCurrentPackageFamilyName.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&buf[0])))
	if r != errorSuccess { // APPMODEL_ERROR_NO_PACKAGE
		return "", false
	}
	return syscall.UTF16ToString(buf[:]), true
}

var redirection struct {
	sync.Mutex
	known, value bool
}

func appDataRedirected() (bool, error) {
	redirection.Lock()
	defer redirection.Unlock()
	if redirection.known {
		return redirection.value, nil
	}
	v, err := writeProbe()
	if err != nil {
		return false, fmt.Errorf("msix: %w", err)
	}
	redirection.known, redirection.value = true, v
	return v, nil
}

func writeProbe() (bool, error) {
	dir := os.Getenv("LOCALAPPDATA")
	if dir == "" {
		return false, errors.New("%LOCALAPPDATA% is not set")
	}
	f, err := os.CreateTemp(dir, "radgo-msix-*.tmp")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	path, err := finalPath(syscall.Handle(f.Fd()))
	if err != nil {
		return false, err
	}
	return inPackageCache(path) && !inPackageCache(f.Name()), nil
}

// finalPath returns the path of the open file as the system has it.
func finalPath(h syscall.Handle) (string, error) {
	buf := make([]uint16, 512)
	for {
		n, _, err := procGetFinalPathNameByHandleW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		if n == 0 {
			return "", fmt.Errorf("GetFinalPathNameByHandle: %w", err)
		}
		if int(n) < len(buf) {
			return syscall.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n+1)
	}
}

func findPackage(family string) (Package, bool, error) {
	if err := procGetPackagesByPackageFamily.Find(); err != nil {
		return Package{}, false, fmt.Errorf("msix: %w: %w", errors.ErrUnsupported, err)
	}
	name, err := syscall.UTF16PtrFromString(family)
	if err != nil {
		return Package{}, false, fmt.Errorf("msix: %w", err)
	}
	// Asked without room for the names, it counts them.
	var count, length uint32
	r, _, _ := procGetPackagesByPackageFamily.Call(uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&count)), 0, uintptr(unsafe.Pointer(&length)), 0)
	if r != errorSuccess && r != errorInsufficientBuffer {
		return Package{}, false, fmt.Errorf("msix: GetPackagesByPackageFamily: %w", syscall.Errno(r))
	}
	if count == 0 {
		return Package{}, false, nil
	}
	aliases, err := aliasesOf(family)
	if err != nil {
		return Package{}, false, fmt.Errorf("msix: %w", err)
	}
	return Package{Family: family, Aliases: aliases}, true, nil
}

// aliasesOf lists the aliases of family that can be started now. They are
// reparse points that os.Stat may fail on; ReadDir does not follow them.
func aliasesOf(family string) ([]string, error) {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return nil, errors.New("%LOCALAPPDATA% is not set")
	}
	dir := filepath.Join(local, "Microsoft", "WindowsApps", family)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".exe") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out, nil
}
