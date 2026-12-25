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

// splitArgs takes the channel argument that Start puts after HelperArg:
// the pipe name and its owner. Any program can start the helper with any
// arguments (SR0 I1), so the name must be exactly the form Start makes
// before anything opens it (SR0 I3): never a UNC path, which would make
// the elevated helper authenticate to another host, and never a file.
func splitArgs(args []string) (string, []string, error) {
	if len(args) < 3 {
		return "", nil, errors.New("elevate: the helper has no channel argument")
	}
	if _, _, err := parseChannelArg(args[2]); err != nil {
		return "", nil, err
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
// pipe and that the user named in arg owns it, and watches the server's
// process: when it exits the channel is closed, so Serve ends. Without a
// handle on that process (openPipe), the pipes alone end the channel:
// Windows closes the caller's ends when it exits.
func channel(arg string, c *Caller) (io.Reader, io.Writer, error) {
	f, server, err := openPipe(arg)
	if err != nil {
		return nil, nil, err
	}
	if server == 0 {
		return f, f, nil
	}
	c.SID = processUser(server)
	go func() {
		syscall.WaitForSingleObject(server, syscall.INFINITE)
		syscall.CloseHandle(server)
		f.Close()
	}()
	return f, f, nil
}

// openProcess is OpenProcess; tests make it refuse.
var openProcess = syscall.OpenProcess

// openPipe opens the channel's two pipes as the helper does: the name in
// arg (channelArg) to read, replyName(name) to write. Both must belong to
// the owner in arg, which holds whether or not that user's process can be
// opened or still runs. It returns them with a handle on the
// server's process (SYNCHRONIZE and query rights only), which must be
// the same process for both. The handle is 0 when this account may not
// open that process: an administrator who approves a standard user's
// prompt runs the helper as another user, and a process lets in only its
// own user, SYSTEM and its logon session.
func openPipe(arg string) (*duplex, syscall.Handle, error) {
	name, owner, err := parseChannelArg(arg)
	if err != nil {
		return nil, 0, err
	}
	const fileReadAttributes = 0x80
	var hs [2]syscall.Handle
	closeAll := func() {
		for _, h := range hs {
			if h != 0 {
				syscall.CloseHandle(h)
			}
		}
	}
	var proc syscall.Handle
	fail := func(err error) (*duplex, syscall.Handle, error) {
		closeAll()
		if proc != 0 {
			syscall.CloseHandle(proc)
		}
		return nil, 0, err
	}
	var server uint32
	for i, n := range []string{name, replyName(name)} {
		access := uint32(syscall.GENERIC_READ)
		if i == 1 {
			access = syscall.GENERIC_WRITE | fileReadAttributes
		}
		p, err := syscall.UTF16PtrFromString(n)
		if err != nil {
			return fail(err)
		}
		h, err := syscall.CreateFile(p, access, 0, nil, syscall.OPEN_EXISTING,
			win32.FILE_FLAG_OVERLAPPED|win32.SECURITY_SQOS_PRESENT|win32.SECURITY_IDENTIFICATION, 0)
		if err != nil {
			return fail(fmt.Errorf("elevate: opening the channel: %w", err))
		}
		hs[i] = h
		if t, err := syscall.GetFileType(h); err != nil || t != syscall.FILE_TYPE_PIPE {
			return fail(errors.New("elevate: the channel is not a pipe"))
		}
		// GENERIC_READ and GENERIC_WRITE both include READ_CONTROL.
		sd, err := win32.GetKernelObjectSecurity(win32.Handle(h), win32.OWNER_SECURITY_INFORMATION)
		if err != nil {
			return fail(fmt.Errorf("elevate: the channel's owner: %w", err))
		}
		if err := checkPipeOwner(sd, owner); err != nil {
			return fail(err)
		}
		pid, err := win32.GetNamedPipeServerProcessId(win32.Handle(h))
		if err != nil {
			return fail(fmt.Errorf("elevate: the channel's server: %w", err))
		}
		if i == 0 {
			// Hold the server's process from the first pipe on, so its
			// pid cannot be reused by whoever serves the second.
			server = pid
			proc, err = openProcess(win32.SYNCHRONIZE|win32.PROCESS_QUERY_LIMITED_INFORMATION, false, server)
			if err == syscall.ERROR_ACCESS_DENIED {
				proc = 0
			} else if err != nil {
				return fail(fmt.Errorf("elevate: the channel's server process: %w", err))
			}
			continue
		}
		gone := false
		if proc != 0 {
			r, _ := syscall.WaitForSingleObject(proc, 0)
			gone = r == waitObject0
		}
		if pid != server || gone {
			return fail(fmt.Errorf("elevate: the channel's pipes have different servers (%d, %d)", server, pid))
		}
	}
	// The first pipe is still served, so its server was alive when
	// OpenProcess ran: proc is that process, not a reuse of its pid.
	// Without proc, the same check says that the first server was still
	// there when the second pipe named the same pid.
	// Start writes nothing before the helper's hello, so data already
	// waiting is refused too: a closed pipe with data left in it would
	// still peek as open.
	if n, err := win32.PeekNamedPipe(win32.Handle(hs[0])); err != nil || n != 0 {
		return fail(fmt.Errorf("elevate: the channel's server went away or spoke first (%d bytes, %v)", n, err))
	}
	return &duplex{r: os.NewFile(uintptr(hs[0]), name), w: os.NewFile(uintptr(hs[1]), replyName(name))}, proc, nil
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
