//go:build windows && go1.25

package elevate

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// splitArgs takes the pipe name that Start puts after HelperArg. Any
// program can start the helper with any arguments (SR0 I1), so the
// name must be exactly the form Start makes before anything opens it
// (SR0 I3): never a UNC path, which would make the elevated helper
// authenticate to another host, and never a file.
func splitArgs(args []string) (string, []string, error) {
	if len(args) < 3 || !validPipeName(args[2]) {
		return "", nil, errors.New("elevate: the helper's channel argument is not a radlib-elevate pipe name")
	}
	return args[2], args[3:], nil
}

// prepare resets the environment (SR0 B2). In admin approval mode the
// elevated process gets the user's own environment, HKCU\Environment
// included, which the unelevated user can write; so nothing of it is
// kept. Then the working folder is System32.
func prepare() (Caller, error) {
	c := Caller{UID: -1}
	win, err := win32.GetSystemWindowsDirectory()
	if err != nil {
		return c, fmt.Errorf("elevate: Windows folder: %w", err)
	}
	sys32 := win + `\System32`
	os.Clearenv()
	fixedEnv("SystemRoot="+win, "windir="+win, "PATH="+sys32+";"+win, "TEMP="+win+`\Temp`, "TMP="+win+`\Temp`)
	if err := os.Chdir(sys32); err != nil {
		return c, err
	}
	return c, nil
}

// channel opens the caller's pipe (SR0 I3) as a client that the server
// may identify but not act as (SECURITY_IDENTIFICATION), checks it is a
// pipe, and watches the server's process: when it exits the channel is
// closed, so Serve ends.
func channel(name string, c *Caller) (io.Reader, io.Writer, error) {
	f, server, err := openPipe(name)
	if err != nil {
		return nil, nil, err
	}
	c.SID = processUser(server)
	go func() {
		syscall.WaitForSingleObject(server, syscall.INFINITE)
		syscall.CloseHandle(server)
		f.Close()
	}()
	return f, f, nil
}

// openPipe opens pipe name as the helper does and returns it with a
// handle on the server's process (SYNCHRONIZE and query rights only).
func openPipe(name string) (*os.File, syscall.Handle, error) {
	if !validPipeName(name) {
		return nil, 0, errors.New("elevate: not a radlib-elevate pipe name")
	}
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, 0, err
	}
	h, err := syscall.CreateFile(n, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING,
		win32.FILE_FLAG_OVERLAPPED|win32.SECURITY_SQOS_PRESENT|win32.SECURITY_IDENTIFICATION, 0)
	if err != nil {
		return nil, 0, fmt.Errorf("elevate: opening the channel: %w", err)
	}
	fail := func(err error) (*os.File, syscall.Handle, error) {
		syscall.CloseHandle(h)
		return nil, 0, err
	}
	if t, err := syscall.GetFileType(h); err != nil || t != syscall.FILE_TYPE_PIPE {
		return fail(errors.New("elevate: the channel is not a pipe"))
	}
	pid, err := win32.GetNamedPipeServerProcessId(win32.Handle(h))
	if err != nil {
		return fail(fmt.Errorf("elevate: the channel's server: %w", err))
	}
	p, err := syscall.OpenProcess(win32.SYNCHRONIZE|win32.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return fail(fmt.Errorf("elevate: the channel's server process: %w", err))
	}
	return os.NewFile(uintptr(h), name), p, nil
}

// processUser is the SID of a process's token user, "" when it cannot
// be read. Informational only (Caller).
func processUser(p syscall.Handle) string {
	var t syscall.Token
	if err := syscall.OpenProcessToken(p, syscall.TOKEN_QUERY, &t); err != nil {
		return ""
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return ""
	}
	s, err := u.User.Sid.String()
	if err != nil {
		return ""
	}
	return s
}
