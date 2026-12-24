package service

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// maxSocketsPerName bounds what launch_activate_socket returns; a name
// has one socket for each address it was opened on.
const maxSocketsPerName = 1024

func inheritSockets() ([]Socket, error) {
	names := os.Getenv(launchdSocketsEnv)
	os.Unsetenv(launchdSocketsEnv)
	if names == "" {
		return nil, nil
	}
	libc := ffi.Library(ffi.RTLD_DEFAULT)
	activate, err := libc.Sym("launch_activate_socket")
	if err != nil {
		return nil, fmt.Errorf("service: %w", err)
	}
	free, err := libc.Sym("free")
	if err != nil {
		return nil, fmt.Errorf("service: %w", err)
	}
	var socks []Socket
	for _, name := range strings.Split(names, ":") {
		fds, err := activateSocket(activate, free, name)
		if errors.Is(err, syscall.ESRCH) && len(socks) == 0 {
			// Not a launchd job: a child of one that inherited the
			// variable, or started by hand with it.
			return nil, nil
		}
		if err != nil {
			for _, s := range socks {
				s.File.Close()
			}
			return nil, fmt.Errorf("service: launch_activate_socket %q: %w", name, err)
		}
		for _, fd := range fds {
			syscall.CloseOnExec(fd)
			socks = append(socks, Socket{Name: name, File: os.NewFile(uintptr(fd), name)})
		}
	}
	return socks, nil
}

// activateSocket calls int launch_activate_socket(const char *name,
// int **fds, size_t *cnt) and frees the array it returns.
func activateSocket(activate, free uintptr, name string) ([]int, error) {
	cname := ffi.CString(name)
	var array *int32 // C memory
	var n uintptr
	f := new(ffi.Frame)
	f.Ptr(unsafe.Pointer(&cname[0])).Ptr(unsafe.Pointer(&array)).Ptr(unsafe.Pointer(&n))
	if err := f.Call(activate); err != nil {
		return nil, err
	}
	runtime.KeepAlive(cname)
	if errno := int32(f.R0); errno != 0 {
		return nil, syscall.Errno(errno)
	}
	if array == nil {
		return nil, nil
	}
	defer ffi.Call(free, uintptr(unsafe.Pointer(array)))
	if n > maxSocketsPerName {
		return nil, fmt.Errorf("%d descriptors", n)
	}
	fds := make([]int, n)
	for i, fd := range unsafe.Slice(array, n) {
		fds[i] = int(fd)
	}
	return fds, nil
}
