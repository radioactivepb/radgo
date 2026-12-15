# Bug hunt 4: sys/ and app/ (AREA=sysapp, NN=02), main 99260141

Worker model: Opus 5.5 (claude-opus-5-5). Worktree /home/user/work/wt-sysapp (removed at the end). Repro tests: repro-tests/app/build/, repro-tests/sys/idle/, repro-tests/sys/memfd/ (zz_b4_sysapp_test.go).

## Findings (CONFIRMED)

## SYSAPP-1: app/build: Publish and the AppImage runtime download follow https to http redirects (token sent in the clear)

- Severity: low
- Labels: bug, security
- needs_josh: false
- File:line: app/build/release.go:215, app/build/pack.go:210 (secureURL at pack.go:244)
- Status: CONFIRMED (test)

**What is wrong:** `Publish` (app/build/release.go:215, `http.DefaultClient` when `ForgejoRelease.Client` is nil) and the AppImage runtime download (app/build/pack.go:210, always `http.DefaultClient`) check only the first URL with `secureURL` (app/build/pack.go:244). `net/http` then follows an https to http redirect, and keeps the `Authorization` header when the redirect stays on the same host. So the release token (and the release-creation POST body, which a 307 resends) goes over plain http, and an unpinned AppImage runtime (the default: `RuntimeSHA256` is empty unless set) can be fetched over http and swapped by anyone on the path.

This is audit S2 from the v0.5.0 security audit (release/sec-v050-audit.md, "S2 (Low)"), listed as a known issue in release/v0.5.0-notes.md:198 and DECISIONS.md:76 ("fixed if it is ready in time, otherwise listed as a known issue"). The planned branch `fix/build-redirect-http` was never merged and no issue was filed; it is still present at 99260141. The audit had it from reading only; this is a test.

**Trigger:** the https server (or a proxy or CDN in front of it) answers a request with a redirect to `http://` on its own name.

**Impact:** release token with write access sent in the clear; tampered runtime embedded in every AppImage built.

**Suggested fix:** give both requests a client whose `CheckRedirect` runs `secureURL` on each hop (wrap a caller-supplied `Client` the same way, keeping its own `CheckRedirect`).

**Repro** (app/build/zz_b4_sysapp_test.go; swaps `http.DefaultTransport` for a fake that answers every https request with a 307 to the same URL over http):

```go
package build

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// redirectTransport answers every https request with a 307 to the same
// path over plain http on the same host, and records what reaches http.
type redirectTransport struct {
	mu       sync.Mutex
	httpAuth []string // Authorization headers sent over plain http
}

func (rt *redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		io.Copy(io.Discard, req.Body)
		req.Body.Close()
	}
	if req.URL.Scheme == "https" {
		u := *req.URL
		u.Scheme = "http"
		h := http.Header{"Location": {u.String()}}
		return &http.Response{StatusCode: 307, Status: "307 Temporary Redirect", Header: h,
			Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	}
	rt.mu.Lock()
	rt.httpAuth = append(rt.httpAuth, req.Method+" "+req.URL.String()+" Authorization="+req.Header.Get("Authorization"))
	rt.mu.Unlock()
	return &http.Response{StatusCode: 404, Status: "404 Not Found", Header: http.Header{},
		Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
}

// Publish checks only the first URL with secureURL; http.DefaultClient
// then follows an https -> http redirect on the same host and keeps the
// Authorization header, so the release token crosses the network in the
// clear (audit S2, v0.5.0, never fixed).
func TestB4PublishRedirectToHTTPLeaksToken(t *testing.T) {
	rt := &redirectTransport{}
	old := http.DefaultTransport
	http.DefaultTransport = rt
	defer func() { http.DefaultTransport = old }()

	b, _ := newTest(t, t.TempDir(), "p")
	b.Publish("p", &ForgejoRelease{Server: "https://forge.example", Repo: "me/app", Tag: "v1", Token: "secret-token"})
	err := b.Run(context.Background())
	t.Logf("Run: %v", err)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, r := range rt.httpAuth {
		if strings.Contains(r, "secret-token") {
			t.Errorf("token sent over plain http after a redirect: %s", r)
		}
	}
}
```

`go test -count=1 -run TestB4PublishRedirectToHTTPLeaksToken -v ./app/build`

```
zz_b4_sysapp_test.go:56: token sent over plain http after a redirect: GET http://forge.example/api/v1/repos/me/app/releases/tags/v1 Authorization=token secret-token
zz_b4_sysapp_test.go:56: token sent over plain http after a redirect: POST http://forge.example/api/v1/repos/me/app/releases Authorization=token secret-token
--- FAIL: TestB4PublishRedirectToHTTPLeaksToken (0.00s)
```

## SYSAPP-2: sys/idle: Watch reports another session's logind Lock/Unlock as this session's

- Severity: low
- Labels: bug
- needs_josh: false
- File:line: sys/idle/linux.go:137 (consumed in sys/idle/idle.go Watch, check(&l))
- Status: CONFIRMED (test)

**What is wrong:** `lockEvents` (sys/idle/linux.go:137) subscribes to `org.freedesktop.login1.Session` `Lock`/`Unlock` on the system bus with no `Path`. logind sends these on the object path of the session being locked (`/org/freedesktop/login1/session/<id>`), so a Lock or Unlock of any session on the machine (another user's session under fast user switching, a greeter session, `loginctl lock-session <other>`) reaches `Watch` as this session's lock state. `Watch` takes the signal's value as-is (`check(&l)` in sys/idle/idle.go), so it sends `Event{Locked: true}` (or `false` while this session is in fact locked) and corrects it only at the next poll (up to 5 s later, then emitting a second, opposite event).

**Trigger:** any other session on the same machine locks or unlocks.

**Impact:** wrong lock events: an app that reacts to Locked (pauses, hides content, locks a vault, or does the reverse on Unlock) acts on another user's session. Unlock of another session while ours is locked briefly reports this session unlocked.

**Suggested fix:** resolve this session's object path first (`GetSession("auto")` / `GetSessionByPID` on the Manager, or read the `Id` property of `/org/freedesktop/login1/session/auto` and build the path) and set `Match.Path` to it; `session/auto` itself is never the path signals are sent on.

**Repro** (sys/idle/zz_b4_sysapp_test.go; private session and system buses via the package's `startBus`):

```go
//go:build unix && !darwin

package idle

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/internal/testutil"
	"git.radon.win/radon/radlib-go/sys/dbus"
)

// lockEvents subscribes to login1 Session.Lock/Unlock with no Path, so a
// Lock signal for any session on the machine (another user's, a greeter's)
// is reported by Watch as this session locking.
func TestB4WatchOtherSessionLock(t *testing.T) {
	ss := startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	sys := startBus(t, "DBUS_SYSTEM_BUS_ADDRESS")
	ss.Export(ssPath, ssName, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetSessionIdleTime": {Out: "u", Call: func(*dbus.Message, []any) ([]any, error) { return []any{uint32(0)}, nil }},
		"GetActive":          {Out: "b", Call: func(*dbus.Message, []any) ([]any, error) { return []any{false}, nil }},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(20*time.Second, 80*time.Second))
	defer cancel()
	ss.RequestName(ctx, ssName, dbus.NameFlagDoNotQueue)
	sys.RequestName(ctx, login, dbus.NameFlagDoNotQueue)

	events, err := Watch(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-events:
		if ev.Locked {
			t.Fatalf("first event %+v", ev)
		}
	case <-time.After(testutil.Scale(8 * time.Second)):
		t.Fatal("no first event")
	}
	time.Sleep(200 * time.Millisecond) // let the subscriptions settle
	// Another session (not ours) is locked.
	sys.Emit("/org/freedesktop/login1/session/c99", sessIfc, "Lock", "")
	select {
	case ev := <-events:
		if ev.Locked {
			t.Errorf("Watch reported %+v after another session's Lock; this session's screen saver says unlocked", ev)
		}
	case <-time.After(time.Second):
	}
}
```

`go test -count=1 -run TestB4WatchOtherSessionLock -v ./sys/idle`

```
zz_b4_sysapp_test.go:47: Watch reported {Idle:false Locked:true For:0s} after another session's Lock; this session's screen saver says unlocked
--- FAIL: TestB4WatchOtherSessionLock (0.26s)
```

## SYSAPP-3: sys/memfd: a second File.Close closes an unrelated descriptor

- Severity: low
- Labels: bug
- needs_josh: false
- File:line: sys/memfd/memfd.go:123-129
- Status: CONFIRMED (test)

**What is wrong:** `(*File).Close` (sys/memfd/memfd.go:123-129) unmaps and calls `syscall.Close(f.FD)` but never marks the File closed (FD stays set). A second Close, such as the common `defer f.Close()` after an explicit `f.Close()`, closes whatever descriptor has since been given the same number: another file, a socket, a pipe of the same process (often a different goroutine's). `os.File` guards against exactly this.

**Trigger:** call Close twice on a `*memfd.File` while any other descriptor is opened in between (any goroutine).

**Impact:** an unrelated descriptor of the program is closed under its owner: later I/O on it fails with EBADF, or worse, goes to yet another file that reuses the number.

**Suggested fix:** in Close, return an error (or nil) if already closed, and set `f.FD = -1` after closing; e.g. `if f.FD < 0 { return os.ErrClosed }; err := syscall.Close(f.FD); f.FD = -1; return err`. Resize should also refuse a closed File.

**Repro** (sys/memfd/zz_b4_sysapp_test.go):

```go
//go:build linux

package memfd

import (
	"os"
	"testing"
)

// Close does not mark the File closed: a second Close (a deferred Close
// after an explicit one) closes whatever descriptor now has the same
// number, here an unrelated *os.File.
func TestB4DoubleCloseClosesOtherFD(t *testing.T) {
	f, err := Create("b4", 4096)
	if err != nil {
		t.Fatal(err)
	}
	fd := f.FD
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := os.Open("/dev/null") // takes the lowest free number: fd
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if int(other.Fd()) != fd {
		t.Skipf("descriptor %d not reused (got %d)", fd, other.Fd())
	}
	err = f.Close()
	t.Logf("second Close: %v", err)
	if _, serr := other.Stat(); serr != nil {
		t.Errorf("second Close of the memfd closed an unrelated file (fd %d): %v", fd, serr)
	}
}
```

`go test -count=1 -run TestB4DoubleCloseClosesOtherFD -v ./sys/memfd`

```
zz_b4_sysapp_test.go:31: second Close: <nil>
zz_b4_sysapp_test.go:33: second Close of the memfd closed an unrelated file (fd 5): stat /dev/null: bad file descriptor
--- FAIL: TestB4DoubleCloseClosesOtherFD (0.00s)
```


## Hunt 3 fix check

All five hunt 3 findings in this area (#237-#241) hold:

- sys/autostart #241: hunt 3 repro TestBughuntIDTraversal now fails only at its own `t.Fatal(err)` because Enable returns `autostart: invalid App.ID "../../escaped"` (the fix); the ported TestIDTraversal (bughunt3_test.go) passes. Fix covers Enable, Disable, Enabled on xdg and launchd.
- sys/dbus #240: hunt 3 TestBughuntRequestNameEmptyReply passes; ported TestNameCallsBadReply passes (also checks wrong-type values).
- sys/fswatch #239: TestBughuntSameInodeTwoPaths passes; ported TestSameInodeTwoPaths passes.
- sys/keyring #237/#238: hunt 3 file collides with the ported helper (countFDs redeclared); with the helper renamed, TestBughuntFDLeak and TestBughuntUnrequestedReply pass; ported TestForgedReplyIgnored and TestForeignFilesClosed pass.

Near misses checked: the fswatch fix's rename pairing across paths (moves keyed by cookie, cleared per read; From under the same base when wd matches), stale-wd handling in add, IN_IGNORED with several paths: no bug found. The dbus fix: other helpers (GetProperty, GetAllProperties) already check lengths. autostart checkID: no Windows backend (other.go returns ErrUnsupported), so drive-letter or ADS names do not apply.

Cross-builds: `GOOS=windows go vet ./sys/... ./app/...` and `GOOS=darwin go vet ./sys/... ./app/...` are clean.

## Suspected (not filed)

- sys/portal request (portal.go, request after call1): when the portal returns a handle other than the predicted one, the handle is registered only after the method reply arrives. The reply goes straight to the waiter from the reader goroutine, while the Response signal goes through the dispatch queue, so a fast Response can be looked up before the re-registration and dropped, and request then waits until ctx ends. Only portals older than xdg-desktop-portal 0.9 (no handle_token) return another handle, so this was not tested.
- sys/portal Close racing a request in that same mismatch path can leave a re-added channel that is never closed (request waits for ctx). Narrow window; not tested.
- sys/keyring keychain_darwin goString stops at the first NUL, so a service or account holding NUL (accepted by str(), which passes a length) reads back truncated in Search. Not tested (no Mac). Low value.
- sys/dirs checkPrivate does not follow symlinked ancestors to check the target's parents (a user-owned link into a world-writable, non-sticky directory passes). Needs the user to have made such a link; not filed.

## Coverage

- Fix check and near misses: sys/autostart, sys/dbus (RequestName/NameHasOwner), sys/fswatch inotify, sys/keyring.
- Read: app/update (update.go, install.go, version.go), app/instance, app/build release.go and pack.go download/secureURL, sys/memfd, sys/dirs private_unix.go, sys/mpris player.go (all peer-callable methods and property setters), sys/dbus client.go (read, dispatch, serve, serveProps), sys/tray sni.go (dbusmenu handlers), sys/portal portal.go, sys/idle (linux.go, idle.go), sys/notify freedesktop.go, sys/autostart xdg.go (desktop entry escaping checked with a test), sys/win32 strings.go, clipboard_windows.go, registry_windows.go, sys/keyring keychain_darwin.go (first half).
- Not reached: sys/fileop, sys/serial, sys/ffi, sys/objc, the rest of sys/win32, darwin backends of tray, notify, hotkey, assoc, power, idle; app/pack runtime, app/build steps other than Publish/AppImage runtime.
