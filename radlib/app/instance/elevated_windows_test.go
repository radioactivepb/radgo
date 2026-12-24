package instance

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// An elevated copy has a folder and a name of its own, the name also in
// Options.Dir.
func TestWindowsElevatedPaths(t *testing.T) {
	t.Setenv(testLocalAppData, t.TempDir())
	const id = "org.example.Paths"
	given := &Options{Dir: t.TempDir()}
	get := func(v bool, o *Options) (string, string) {
		setElevated(t, v)
		lock, sock, err := paths(id, o)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Dir(lock) != filepath.Dir(sock) {
			t.Fatalf("lock %q, socket %q", lock, sock)
		}
		return filepath.Dir(sock), filepath.Base(sock)
	}
	for _, o := range []*Options{nil, given} {
		dir, name := get(false, o)
		edir, ename := get(true, o)
		if name == ename || strings.HasPrefix(name, "elevated-") || !strings.HasPrefix(ename, "elevated-") {
			t.Errorf("Options %v: names %q and, elevated, %q", o, name, ename)
		}
		if o == nil && strings.EqualFold(dir, edir) {
			t.Errorf("one folder for both: %q", dir)
		}
	}
}

// Neither copy reaches the other: each takes a lock of its own, and a
// message goes only to the copy of the sender's kind.
func TestWindowsElevatedApart(t *testing.T) {
	if !privilege.Elevated() {
		t.Skip("making the elevated folder needs administrator rights")
	}
	t.Setenv(testLocalAppData, t.TempDir())
	const id = "org.example.Apart"
	got := make(chan string, 2)
	lock := func(v bool, who string) {
		setElevated(t, v)
		in, err := Lock(id, nil)
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		t.Cleanup(func() { in.Close() })
		go func() {
			for m := range in.Messages() {
				got <- who + " got " + string(m.Data)
				m.Reply(nil)
			}
		}()
	}
	lock(true, "elevated")
	setElevated(t, false)
	if err := Send(t.Context(), id, nil, Message{}); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("a normal copy's Send with only the elevated one running: %v", err)
	}
	lock(false, "normal")
	for _, v := range []bool{false, true} {
		setElevated(t, v)
		want, data := "normal got n", "n"
		if v {
			want, data = "elevated got e", "e"
		}
		if err := Send(t.Context(), id, nil, Message{Data: []byte(data)}); err != nil {
			t.Fatal(err)
		}
		if s := <-got; s != want {
			t.Errorf("%q, want %q", s, want)
		}
	}
}

// A program without administrator rights can neither open the elevated
// copy's files, make one beside them, nor connect to its socket.
func TestWindowsElevatedFolderClosed(t *testing.T) {
	if !privilege.Elevated() {
		t.Skip("needs administrator rights")
	}
	t.Setenv(testLocalAppData, t.TempDir())
	setElevated(t, true)
	const id = "org.example.Closed"
	in, err := Lock(id, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	lockPath, sock, err := paths(id, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The same for a normal copy's socket, as a control: the refusals
	// below are the folder's, not something the token cannot do at all.
	setElevated(t, false)
	plain, err := Lock(id, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	_, plainSock, err := paths(id, nil)
	if err != nil {
		t.Fatal(err)
	}

	withoutAdmin(t, func() {
		if err := connect(plainSock); err != nil {
			t.Errorf("control: connecting to the normal socket: %v", err)
		}
		if err := connect(sock); err == nil {
			t.Error("connected to the elevated socket")
		}
		for _, p := range []string{lockPath, filepath.Join(filepath.Dir(lockPath), "planted")} {
			if f, err := os.OpenFile(p, os.O_RDONLY|os.O_CREATE, 0o600); err == nil {
				f.Close()
				t.Errorf("opened %s", p)
			} else if !errors.Is(err, os.ErrPermission) {
				t.Errorf("%s: %v", p, err)
			}
		}
	})
}

func connect(path string) error {
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		return err
	}
	defer syscall.Closesocket(fd)
	return syscall.Connect(fd, &syscall.SockaddrUnix{Name: path})
}

// withoutAdmin runs f on a thread that has this process's token with the
// Administrators group turned to deny-only, as a normal program of the
// same user has it.
func withoutAdmin(t *testing.T, f func()) {
	advapi := win32.NewDLL("advapi32.dll")
	create := advapi.Proc("CreateRestrictedToken")
	impersonate := advapi.Proc("ImpersonateLoggedOnUser")
	revert := advapi.Proc("RevertToSelf")

	admins, err := syscall.StringToSid("S-1-5-32-544")
	if err != nil {
		t.Fatal(err)
	}
	var tok syscall.Token
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.OpenProcessToken(self, syscall.TOKEN_DUPLICATE|syscall.TOKEN_QUERY|syscall.TOKEN_IMPERSONATE|syscall.TOKEN_ASSIGN_PRIMARY, &tok); err != nil {
		t.Fatal(err)
	}
	defer tok.Close()
	disable := struct {
		sid   *syscall.SID
		attrs uint32
	}{sid: admins}
	var low syscall.Token
	if r, _, e := create.Call(uintptr(tok), 0, 1, uintptr(unsafe.Pointer(&disable)), 0, 0, 0, 0, uintptr(unsafe.Pointer(&low))); r == 0 {
		t.Fatalf("CreateRestrictedToken: %v", e)
	}
	defer low.Close()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, e := impersonate.Call(uintptr(low)); r == 0 {
		t.Fatalf("ImpersonateLoggedOnUser: %v", e)
	}
	defer revert.Call()
	f()
}
