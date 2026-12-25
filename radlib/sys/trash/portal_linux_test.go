//go:build linux

package trash

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// portalCall is what the fake portal saw for one TrashFile call.
type portalCall struct {
	path  string // the file the descriptor names
	flags int    // its F_GETFL flags
}

// fakePortal is an org.freedesktop.portal.Trash on a private session
// bus. trash decides each call's result; it may move the item away the
// way the real portal does.
type fakePortal struct {
	mu    sync.Mutex
	calls []portalCall
}

func (p *fakePortal) seen() []portalCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]portalCall(nil), p.calls...)
}

// startPortal starts a private session bus and, unless trash is nil, a
// fake Trash portal on it.
func startPortal(t *testing.T, trash func(c portalCall) uint32) *fakePortal {
	t.Helper()
	testutil.StartBus(t, testutil.SessionBusEnv)
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	if !bus.Conn().CanPassFiles() {
		t.Skip("bus refuses file descriptors")
	}
	p := &fakePortal{}
	if trash == nil {
		return p
	}
	bus.Export(portalPath, portalIface, &dbus.Interface{Methods: map[string]dbus.Method{
		"TrashFile": {In: "h", Out: "u", Call: func(_ *dbus.Message, a []any) ([]any, error) {
			f, _ := a[0].(*os.File)
			if f == nil {
				return []any{uint32(0)}, nil
			}
			defer f.Close()
			fd := f.Fd()
			flags, _, e := syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_GETFL, 0)
			if e != 0 {
				return nil, e
			}
			path, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(fd)))
			if err != nil {
				return nil, err
			}
			c := portalCall{path: path, flags: int(flags)}
			p.mu.Lock()
			p.calls = append(p.calls, c)
			p.mu.Unlock()
			return []any{trash(c)}, nil
		}},
	}})
	if r, err := bus.RequestName(context.Background(), portalName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.NameReplyPrimaryOwner {
		t.Fatal("name", r, err)
	}
	return p
}

// moveTo returns a portal result function that moves the named file into
// dir, as the real portal's g_file_trash would, when accept says so.
func moveTo(t *testing.T, dir string, accept func(portalCall) bool) func(portalCall) uint32 {
	return func(c portalCall) uint32 {
		if !accept(c) {
			return 0
		}
		if err := os.Rename(c.path, filepath.Join(dir, filepath.Base(c.path))); err != nil {
			t.Error(err)
			return 0
		}
		return 1
	}
}

func isOPath(c portalCall) bool { return c.flags&oPath != 0 && c.flags&syscall.O_NOFOLLOW == 0 }

func isRDWR(c portalCall) bool {
	return c.flags&oPath == 0 && c.flags&syscall.O_ACCMODE == syscall.O_RDWR
}

func portalWork(t *testing.T) (work, bin string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work, bin = filepath.Join(root, "work"), filepath.Join(root, "bin")
	for _, d := range []string{work, bin} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return work, bin
}

func TestPortalTrashFileAndFolder(t *testing.T) {
	work, bin := portalWork(t)
	p := startPortal(t, moveTo(t, bin, isOPath))
	file, dir := filepath.Join(work, "f.txt"), filepath.Join(work, "d")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Through Move, as a Snap app would run it.
	asSnap(t)
	for _, item := range []string{file, dir} {
		if err := Move(context.Background(), item); err != nil {
			t.Fatalf("Move(context.Background(), %s) = %v", item, err)
		}
		if _, err := os.Lstat(item); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s still there: %v", item, err)
		}
		if _, err := os.Lstat(filepath.Join(bin, filepath.Base(item))); err != nil {
			t.Errorf("%s not in the portal's trash: %v", item, err)
		}
	}
	calls := p.seen()
	if len(calls) != 2 || calls[0].path != file || calls[1].path != dir {
		t.Fatalf("calls %+v", calls)
	}
	for _, c := range calls {
		if !isOPath(c) {
			t.Errorf("%s: flags %#x, want O_PATH without O_NOFOLLOW", c.path, c.flags)
		}
	}
}

// TestPortalRefused checks that a portal answer other than 1 gives
// ErrNoTrash and leaves the item, and that a regular file is offered a
// second time opened read-write (for sandboxes that may not pass O_PATH).
func TestPortalRefused(t *testing.T) {
	work, _ := portalWork(t)
	p := startPortal(t, func(portalCall) uint32 { return 0 })
	file, dir := filepath.Join(work, "f"), filepath.Join(work, "d")
	os.WriteFile(file, []byte("x"), 0o644)
	os.Mkdir(dir, 0o755)
	for _, item := range []string{file, dir} {
		if err := movePortal(context.Background(), item); !errors.Is(err, ErrNoTrash) {
			t.Errorf("movePortal(%s) = %v, want ErrNoTrash", item, err)
		}
		if _, err := os.Lstat(item); err != nil {
			t.Errorf("%s gone: %v", item, err)
		}
	}
	calls := p.seen()
	if len(calls) != 3 || !isOPath(calls[0]) || !isRDWR(calls[1]) || calls[1].path != file ||
		calls[2].path != dir || !isOPath(calls[2]) {
		t.Errorf("calls %+v", calls)
	}
}

// TestPortalReadWrite is a portal that takes only read-write
// descriptors, as for a Snap app.
func TestPortalReadWrite(t *testing.T) {
	work, bin := portalWork(t)
	startPortal(t, moveTo(t, bin, isRDWR))
	file := filepath.Join(work, "f")
	os.WriteFile(file, []byte("keep"), 0o644)
	if err := movePortal(context.Background(), file); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(bin, "f")); err != nil || string(b) != "keep" {
		t.Errorf("trashed file %q, %v", b, err)
	}
}

func TestPortalLink(t *testing.T) {
	work, bin := portalWork(t)
	p := startPortal(t, moveTo(t, bin, func(portalCall) bool { return true }))
	target, link := filepath.Join(work, "target"), filepath.Join(work, "link")
	os.WriteFile(target, []byte("x"), 0o644)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := movePortal(context.Background(), link); !errors.Is(err, ErrNoTrash) {
		t.Errorf("movePortal(context.Background(), link) = %v, want ErrNoTrash", err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Error("link gone:", err)
	}
	if _, err := os.Lstat(target); err != nil {
		t.Error("target gone:", err)
	}
	if c := p.seen(); len(c) != 0 {
		t.Errorf("portal called: %+v", c)
	}
}

func TestPortalMissing(t *testing.T) {
	work, _ := portalWork(t)
	file := filepath.Join(work, "f")
	os.WriteFile(file, []byte("x"), 0o644)
	// No session bus at all (TestMain points it at nothing).
	if err := movePortal(context.Background(), file); !errors.Is(err, ErrNoTrash) {
		t.Errorf("no bus: %v, want ErrNoTrash", err)
	}
	// A bus without the portal.
	startPortal(t, nil)
	if err := movePortal(context.Background(), file); !errors.Is(err, ErrNoTrash) {
		t.Errorf("no portal: %v, want ErrNoTrash", err)
	}
	if _, err := os.Lstat(file); err != nil {
		t.Error("file gone:", err)
	}
	if err := movePortal(context.Background(), filepath.Join(work, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
}

// TestPortalCtxEndsDuringCall: when ctx ends while the portal call is in
// flight, the error is ctx's and not ErrNoTrash, after which an app offers
// to delete the item for good.
func TestPortalCtxEndsDuringCall(t *testing.T) {
	work, _ := portalWork(t)
	called := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	startPortal(t, func(portalCall) uint32 {
		once.Do(func() { close(called) })
		<-release
		return 0
	})
	defer close(release)
	file := filepath.Join(work, "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	asSnap(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-called
		cancel()
	}()
	err := Move(ctx, file)
	if errors.Is(err, ErrNoTrash) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Move = %v, want context.Canceled and not ErrNoTrash", err)
	}
}

// TestPortalCtxEndsDialing: the same when the session bus never answers.
func TestPortalCtxEndsDialing(t *testing.T) {
	work, _ := portalWork(t)
	file := filepath.Join(work, "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(t.TempDir(), "bus")
	ln, err := net.Listen("unix", sock) // accepts, and says nothing
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+sock)
	asSnap(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := Move(ctx, file); errors.Is(err, ErrNoTrash) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Move = %v, want context.DeadlineExceeded and not ErrNoTrash", err)
	}
	if _, err := os.Lstat(file); err != nil {
		t.Error("file gone:", err)
	}
}

// asSnap makes the test program look like a Snap's: its executable lies
// inside $SNAP.
func asSnap(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SNAP", filepath.Dir(exe))
}

// A $SNAP inherited from a Snap terminal does not send Move to the
// portal.
func TestInheritedSnap(t *testing.T) {
	t.Setenv("SNAP", "/snap/term/3")
	if sandboxed() {
		t.Error("another program's $SNAP counts as a sandbox")
	}
	asSnap(t)
	if !sandboxed() {
		t.Error("a program inside $SNAP is not seen as sandboxed")
	}
}
