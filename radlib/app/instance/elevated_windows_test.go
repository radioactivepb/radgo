package instance

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// shortProgramFiles stands in a short folder for Program Files: one
// under t.TempDir leaves no room for a socket's path.
func shortProgramFiles(t *testing.T) {
	dir, err := os.MkdirTemp(os.Getenv("SystemDrive")+`\`, "ri")
	if err != nil {
		t.Fatal(err)
	}
	old := programFiles
	programFiles = func() (string, error) { return dir, nil }
	t.Cleanup(func() {
		programFiles = old
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
}

// An elevated copy has a folder and a name of its own, the name also in
// Options.Dir, however long that and the ID are.
func TestWindowsElevatedPaths(t *testing.T) {
	t.Setenv(testLocalAppData, t.TempDir())
	long := filepath.Join(testDir(t), strings.Repeat("d", 40))
	if err := os.MkdirAll(long, 0o700); err != nil {
		t.Fatal(err)
	}
	options := []*Options{{Dir: testDir(t)}, {Dir: long}}
	if privilege.Elevated() { // only an administrator can make the folder
		shortProgramFiles(t)
		options = append(options, nil)
	}
	for _, id := range []string{"a", "org.example." + strings.Repeat("p", 40)} {
		for _, o := range options {
			get := func(v bool) (string, string) {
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
			dir, name := get(false)
			edir, ename := get(true)
			if name == ename || strings.HasPrefix(name, "elevated-") || !strings.HasPrefix(ename, "elevated-") {
				t.Errorf("ID %q, Options %v: names %q and, elevated, %q", id, o, name, ename)
			}
			if o == nil && strings.EqualFold(dir, edir) {
				t.Errorf("one folder for both: %q", dir)
			}
		}
	}
}

// In the real Program Files a program without administrator rights can
// neither make anything beside the elevated folder nor move it away, and
// the environment does not say where that is.
func TestWindowsElevatedRealFolder(t *testing.T) {
	if !privilege.Elevated() {
		t.Skip("needs administrator rights")
	}
	root, err := realProgramFiles()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ProgramFiles", t.TempDir())
	t.Setenv(testLocalAppData, "")
	parent := filepath.Join(root, "radgo")
	_, err = os.Stat(parent)
	newParent := errors.Is(err, os.ErrNotExist)
	before, _ := filepath.Glob(filepath.Join(parent, "elevated-*"))
	dir, err := elevatedDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // Remove keeps a folder that is in use
		if !slices.Contains(before, dir) {
			os.Remove(dir)
		}
		if newParent {
			os.Remove(parent)
		}
	})
	if filepath.Dir(dir) != parent {
		t.Fatalf("folder %q, want one in %q", dir, parent)
	}
	withoutAdmin(t, func() {
		planted := filepath.Join(parent, "planted")
		if err := os.Mkdir(planted, 0o700); !errors.Is(err, os.ErrPermission) {
			t.Errorf("made %s: %v", planted, err)
			os.Remove(planted)
		}
		if err := os.Rename(dir, dir+"-moved"); !errors.Is(err, os.ErrPermission) {
			t.Errorf("renamed %s: %v", dir, err)
			os.Rename(dir+"-moved", dir)
		}
	})
}

// Neither copy reaches the other: each takes a lock of its own, and a
// message goes only to the copy of the sender's kind.
func TestWindowsElevatedApart(t *testing.T) {
	if !privilege.Elevated() {
		t.Skip("making the elevated folder needs administrator rights")
	}
	t.Setenv(testLocalAppData, t.TempDir())
	shortProgramFiles(t)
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
	shortProgramFiles(t)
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

	if err := connect(sock); err != nil {
		t.Fatalf("control: connecting to the elevated socket as administrator: %v", err)
	}
	const wsaeacces = syscall.Errno(10013)
	withoutAdmin(t, func() {
		if err := connect(plainSock); err != nil {
			t.Errorf("control: connecting to the normal socket: %v", err)
		}
		if err := connect(sock); !errors.Is(err, wsaeacces) {
			t.Errorf("connecting to the elevated socket: %v, want access denied", err)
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
// Administrators group turned to deny-only and its privileges removed, as
// a normal program of the same user has it.
func withoutAdmin(t *testing.T, f func()) {
	const disableMaxPrivilege = 1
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
	if r, _, e := create.Call(uintptr(tok), disableMaxPrivilege, 1, uintptr(unsafe.Pointer(&disable)), 0, 0, 0, 0, uintptr(unsafe.Pointer(&low))); r == 0 {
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
