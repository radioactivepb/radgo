//go:build windows

package win32

import (
	"runtime"
	"syscall"
	"unsafe"
)

var (
	procShellExecuteExW             = shell32.Proc("ShellExecuteExW")
	procCreateNamedPipeW            = kernel32.Proc("CreateNamedPipeW")
	procConnectNamedPipe            = kernel32.Proc("ConnectNamedPipe")
	procGetNamedPipeClientProcessId = kernel32.Proc("GetNamedPipeClientProcessId")
	procGetNamedPipeServerProcessId = kernel32.Proc("GetNamedPipeServerProcessId")
	procGetFinalPathNameByHandleW   = kernel32.Proc("GetFinalPathNameByHandleW")
	procGetDriveTypeW               = kernel32.Proc("GetDriveTypeW")
	procGetSystemWindowsDirectoryW  = kernel32.Proc("GetSystemWindowsDirectoryW")
	procQueryFullProcessImageNameW  = kernel32.Proc("QueryFullProcessImageNameW")
	procGetProcessId                = kernel32.Proc("GetProcessId")
	procLocalFree                   = kernel32.Proc("LocalFree")
	procGetOverlappedResult         = kernel32.Proc("GetOverlappedResult")
	procPeekNamedPipe               = kernel32.Proc("PeekNamedPipe")
	procGetKernelObjectSecurity     = advapi32.Proc("GetKernelObjectSecurity")
	procGetSecurityDescriptorLength = advapi32.Proc("GetSecurityDescriptorLength")
	procConvertStringSDToSDW        = advapi32.Proc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
)

// ShellExecuteEx runs ShellExecuteExW with info. Size is set for the
// caller. A failure is the call's syscall.Errno (ERROR_CANCELLED when
// the user declined a UAC prompt). Like ShellExecute, it wants COM
// initialized on the calling thread.
func ShellExecuteEx(info *ShellExecuteInfo) error {
	info.Size = uint32(unsafe.Sizeof(*info))
	r, _, err := procShellExecuteExW.Call(uintptr(unsafe.Pointer(info)))
	if r == 0 {
		return lastErr(err)
	}
	return nil
}

// CreateNamedPipe creates a named pipe server end (CreateNamedPipeW).
// sd, if not nil, is a self-relative security descriptor (as returned
// by SecurityDescriptorFromString) for the pipe.
func CreateNamedPipe(name string, openMode, pipeMode, maxInstances, outSize, inSize, timeoutMS uint32, sd []byte) (Handle, error) {
	n, err := utf16z(name)
	if err != nil {
		return 0, err
	}
	var sa *syscall.SecurityAttributes
	if sd != nil {
		sa = &syscall.SecurityAttributes{Length: uint32(unsafe.Sizeof(syscall.SecurityAttributes{})), SecurityDescriptor: uintptr(unsafe.Pointer(&sd[0]))}
	}
	r, _, e := procCreateNamedPipeW.Call(uintptr(unsafe.Pointer(&n[0])), uintptr(openMode), uintptr(pipeMode),
		uintptr(maxInstances), uintptr(outSize), uintptr(inSize), uintptr(timeoutMS), uintptr(unsafe.Pointer(sa)))
	runtime.KeepAlive(sd)
	if Handle(r) == Handle(syscall.InvalidHandle) {
		return 0, lastErr(e)
	}
	return Handle(r), nil
}

// ConnectNamedPipe waits for a client on a pipe server end. With an
// overlapped pipe, pass ov: the error is then ERROR_IO_PENDING while it
// waits, and ERROR_PIPE_CONNECTED when a client came before the call.
func ConnectNamedPipe(h Handle, ov *syscall.Overlapped) error {
	return boolErr(procConnectNamedPipe.Call(uintptr(h), uintptr(unsafe.Pointer(ov))))
}

// GetNamedPipeClientProcessId returns the process ID of a pipe's client.
func GetNamedPipeClientProcessId(h Handle) (uint32, error) {
	var pid uint32
	if err := boolErr(procGetNamedPipeClientProcessId.Call(uintptr(h), uintptr(unsafe.Pointer(&pid)))); err != nil {
		return 0, err
	}
	return pid, nil
}

// GetNamedPipeServerProcessId returns the process ID of a pipe's server.
func GetNamedPipeServerProcessId(h Handle) (uint32, error) {
	var pid uint32
	if err := boolErr(procGetNamedPipeServerProcessId.Call(uintptr(h), uintptr(unsafe.Pointer(&pid)))); err != nil {
		return 0, err
	}
	return pid, nil
}

// GetFinalPathNameByHandle returns the final path of an open file or
// folder (GetFinalPathNameByHandleW with flags; 0 gives a normalized DOS
// path such as \\?\C:\Windows\System32\whoami.exe).
func GetFinalPathNameByHandle(h Handle, flags uint32) (string, error) {
	buf := make([]uint16, 512)
	for {
		r, _, e := procGetFinalPathNameByHandleW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(flags))
		switch {
		case r == 0:
			return "", lastErr(e)
		case int(r) < len(buf):
			return syscall.UTF16ToString(buf[:r]), nil
		case r > 1<<16:
			return "", syscall.ERROR_INSUFFICIENT_BUFFER
		}
		buf = make([]uint16, r+1)
	}
}

// GetDriveType returns the DRIVE_ type of a root folder such as `C:\`.
func GetDriveType(root string) uint32 {
	n, err := utf16z(root)
	if err != nil {
		return DRIVE_UNKNOWN
	}
	r, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(&n[0])))
	return uint32(r)
}

// GetSystemWindowsDirectory returns the shared Windows folder
// (GetSystemWindowsDirectoryW), such as C:\Windows. Unlike
// GetWindowsDirectory it is never a per-user folder on a terminal server.
func GetSystemWindowsDirectory() (string, error) {
	buf := make([]uint16, 260)
	for {
		r, _, e := procGetSystemWindowsDirectoryW.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		switch {
		case r == 0:
			return "", lastErr(e)
		case int(r) < len(buf):
			return syscall.UTF16ToString(buf[:r]), nil
		case r > 1<<15:
			return "", syscall.ERROR_INSUFFICIENT_BUFFER
		}
		buf = make([]uint16, r)
	}
}

// QueryFullProcessImageName returns the full path of a process's
// program file (QueryFullProcessImageNameW with flags; 0 gives a Win32
// path). The handle needs PROCESS_QUERY_LIMITED_INFORMATION.
func QueryFullProcessImageName(h Handle, flags uint32) (string, error) {
	buf := make([]uint16, 1024)
	for {
		n := uint32(len(buf))
		r, _, e := procQueryFullProcessImageNameW.Call(uintptr(h), uintptr(flags), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		if r != 0 {
			return syscall.UTF16ToString(buf[:n]), nil
		}
		if err := lastErr(e); err != syscall.ERROR_INSUFFICIENT_BUFFER || len(buf) >= 1<<15 {
			return "", err
		}
		buf = make([]uint16, 2*len(buf))
	}
}

// GetProcessId returns the ID of the process h refers to (0 on failure).
func GetProcessId(h Handle) uint32 {
	r, _, _ := procGetProcessId.Call(uintptr(h))
	return uint32(r)
}

// GetKernelObjectSecurity returns the self-relative security descriptor
// of an object handle, with the parts info asks for
// (OWNER_SECURITY_INFORMATION, DACL_SECURITY_INFORMATION). The handle
// needs READ_CONTROL.
func GetKernelObjectSecurity(h Handle, info uint32) ([]byte, error) {
	buf := make([]byte, 1024)
	for {
		var need uint32
		r, _, e := procGetKernelObjectSecurity.Call(uintptr(h), uintptr(info), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&need)))
		if r != 0 {
			n, _, _ := procGetSecurityDescriptorLength.Call(uintptr(unsafe.Pointer(&buf[0])))
			if n == 0 || int(n) > len(buf) {
				return nil, syscall.EINVAL
			}
			return buf[:n], nil
		}
		if err := lastErr(e); err != syscall.ERROR_INSUFFICIENT_BUFFER || need <= uint32(len(buf)) || need > 1<<20 {
			return nil, err
		}
		buf = make([]byte, need)
	}
}

// SecurityDescriptorFromString converts SDDL text ("D:P(A;;GA;;;BA)")
// to a self-relative security descriptor in Go memory
// (ConvertStringSecurityDescriptorToSecurityDescriptorW).
func SecurityDescriptorFromString(sddl string) ([]byte, error) {
	s, err := utf16z(sddl)
	if err != nil {
		return nil, err
	}
	var p uintptr
	var n uint32
	r, _, e := procConvertStringSDToSDW.Call(uintptr(unsafe.Pointer(&s[0])), 1, uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return nil, lastErr(e)
	}
	defer procLocalFree.Call(p)
	out := make([]byte, n)
	copy(out, unsafe.Slice((*byte)(ptrFrom(p)), n))
	return out, nil
}

// GetOverlappedResult returns the bytes moved by overlapped operation ov
// on h. With wait it blocks until the operation ends; without, an
// unfinished one gives ERROR_IO_INCOMPLETE.
func GetOverlappedResult(h Handle, ov *syscall.Overlapped, wait bool) (uint32, error) {
	var n uint32
	if err := boolErr(procGetOverlappedResult.Call(uintptr(h), uintptr(unsafe.Pointer(ov)), uintptr(unsafe.Pointer(&n)), b2u(wait))); err != nil {
		return n, err
	}
	return n, nil
}

// PeekNamedPipe returns the bytes waiting in pipe h without reading
// them. It fails (ERROR_BROKEN_PIPE) once the other end is closed.
func PeekNamedPipe(h Handle) (uint32, error) {
	var avail uint32
	if err := boolErr(procPeekNamedPipe.Call(uintptr(h), 0, 0, 0, uintptr(unsafe.Pointer(&avail)), 0)); err != nil {
		return 0, err
	}
	return avail, nil
}
