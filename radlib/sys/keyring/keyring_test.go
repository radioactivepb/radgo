//go:build unix

package keyring

// These tests run a fake Secret Service on a private dbus-daemon, so they
// can drive the paths a real keyring rarely takes: prompts, dismissal,
// locked collections, services without encryption, and hostile replies.
//
// TestLive (live_test.go) runs against a real service instead, for
// example:
//
//	dbus-daemon --session --fork --print-address > /tmp/kr/addr
//	echo -n pw | DBUS_SESSION_BUS_ADDRESS=$(cat /tmp/kr/addr) HOME=/tmp/kr/home \
//		XDG_RUNTIME_DIR=/tmp/kr/run gnome-keyring-daemon --unlock --components=secrets
//	KEYRING_TEST_BUS=$(cat /tmp/kr/addr) go test -run Live -v .

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// startBus runs a private session bus for the test and returns its
// address. It starts no services: the stock session configuration would
// start an installed gnome-keyring when a test asks for a missing
// service (#187).
func startBus(t *testing.T) string {
	t.Helper()
	testutil.StartBus(t, testutil.SessionBusEnv)
	return os.Getenv(testutil.SessionBusEnv)
}

const (
	fakeColl    = "/org/freedesktop/secrets/collection/login"
	fakeSession = "/org/freedesktop/secrets/session/s1"
)

type fakeItem struct {
	label  string
	attrs  map[string]string
	secret []byte
	ctype  string // content type the client declared
	mod    uint64
	locked bool
}

// fakeService implements enough of the Secret Service for the tests.
type fakeService struct {
	t   *testing.T
	bus *dbus.Conn

	mu sync.Mutex
	// Behaviour.
	lastType     string        // content type of the last secret received
	noDH         bool          // OpenSession with DH answers NotSupported
	badPub       bool          // DH answer is a degenerate public key
	noAlias      bool          // ReadAlias finds nothing until CreateCollection
	dismiss      bool          // prompts are dismissed
	hang         bool          // prompts never complete
	spoof        bool          // another client sends a forged Completed first
	badPad       bool          // GetSecret returns bad padding
	wrongSession bool          // GetSecret returns another session's secret
	locked       bool          // the collection is locked
	silent       string        // Iface.Member of a call never answered
	hold         string        // Iface.Member of a call answered only after release
	held         chan struct{} // gets a value when the held call arrives
	release      chan struct{} // closed to answer the held call
	promptDelay  time.Duration // prompts complete after this long

	// State.
	key      []byte // nil for plain sessions
	created  bool
	items    map[string]*fakeItem
	next     int
	calls    []string // Iface.Member of every call
	window   string   // last Prompt's window
	actions  map[string]func() (bool, dbus.Variant)
	dismissd []string
}

func newFake(t *testing.T, setup func(*fakeService)) *fakeService {
	startBus(t)
	bus, err := dbus.Dial()
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeService{t: t, bus: bus, items: map[string]*fakeItem{}, actions: map[string]func() (bool, dbus.Variant){}}
	if setup != nil {
		setup(f)
	}
	if _, err := bus.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", false, busName, uint32(4)); err != nil {
		t.Fatal(err)
	}
	owned := make(chan bool)
	go f.serve(owned)
	select {
	case <-owned:
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("fake service never owned its name")
	}
	t.Cleanup(func() { bus.Close() })
	return f
}

func (f *fakeService) called(member string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasSuffix(c, "."+member) {
			n++
		}
	}
	return n
}

func (f *fakeService) serve(owned chan bool) {
	for {
		m, err := f.bus.Read()
		if err != nil {
			return
		}
		if m.Type == dbus.Signal && m.Member == "NameAcquired" {
			if vs, _ := m.Values(); len(vs) == 1 && vs[0] == busName {
				close(owned)
			}
			continue
		}
		if m.Type != dbus.MethodCall {
			continue
		}
		vs, err := m.Values()
		if err != nil {
			f.bus.ReplyError(m, "org.freedesktop.DBus.Error.InvalidArgs")
			continue
		}
		f.mu.Lock()
		f.calls = append(f.calls, m.Iface+"."+m.Member)
		switch m.Iface + "." + m.Member {
		case f.silent:
		case f.hold:
			go func() {
				f.held <- struct{}{}
				<-f.release
				f.mu.Lock()
				f.handle(m, vs)
				f.mu.Unlock()
			}()
		default:
			f.handle(m, vs)
		}
		f.mu.Unlock()
	}
}

// promptPath registers what a prompt does when shown and returns its path.
func (f *fakeService) promptPath(action func() (bool, dbus.Variant)) string {
	f.next++
	p := fmt.Sprintf("/org/freedesktop/secrets/prompt/p%d", f.next)
	f.actions[p] = action
	return p
}

func (f *fakeService) handle(m *dbus.Message, vs []any) {
	locked := func() { f.bus.ReplyError(m, "org.freedesktop.Secret.Error.IsLocked") }
	switch m.Iface + "." + m.Member {
	case ifService + ".OpenSession":
		switch vs[0] {
		case algDH:
			if f.noDH {
				f.bus.ReplyError(m, "org.freedesktop.DBus.Error.NotSupported")
				return
			}
			srv, err := newDHKey(rand.Reader)
			if err != nil {
				f.t.Error(err)
				return
			}
			if f.key, err = srv.sessionKey(vs[1].([]byte)); err != nil {
				f.t.Error(err)
				return
			}
			pub := srv.pub
			if f.badPub {
				pub = []byte{1}
			}
			f.bus.ReplyValues(m, "vo", dbus.Variant{Sig: "ay", Value: pub}, fakeSession)
		case "plain":
			f.key = nil
			f.bus.ReplyValues(m, "vo", dbus.Variant{Sig: "s", Value: ""}, fakeSession)
		default:
			f.bus.ReplyError(m, "org.freedesktop.DBus.Error.NotSupported")
		}
	case ifService + ".ReadAlias":
		if f.noAlias && !f.created {
			f.bus.ReplyValues(m, "o", "/")
			return
		}
		f.bus.ReplyValues(m, "o", fakeColl)
	case ifService + ".CreateCollection":
		f.bus.ReplyValues(m, "oo", "/", f.promptPath(func() (bool, dbus.Variant) {
			f.created = true
			return false, dbus.Variant{Sig: "o", Value: fakeColl}
		}))
	case ifService + ".Unlock":
		paths := vs[0].([]string)
		f.bus.ReplyValues(m, "aoo", []string{}, f.promptPath(func() (bool, dbus.Variant) {
			f.locked = false
			for _, p := range paths {
				if it := f.items[p]; it != nil {
					it.locked = false
				}
			}
			return false, dbus.Variant{Sig: "ao", Value: paths}
		}))
	case ifPrompt + ".Prompt":
		f.window = vs[0].(string)
		act := f.actions[m.Path]
		delete(f.actions, m.Path)
		f.bus.ReplyValues(m, "")
		if act == nil {
			return
		}
		switch {
		case f.hang:
		case f.dismiss:
			f.bus.EmitValues(m.Path, ifPrompt, "Completed", "bv", true, dbus.Variant{Sig: "s", Value: ""})
		case f.spoof:
			evil, err := dbus.Dial()
			if err != nil {
				f.t.Error(err)
				return
			}
			evil.EmitValues(m.Path, ifPrompt, "Completed", "bv", false, dbus.Variant{Sig: "o", Value: "/evil"})
			evil.Close()
			path := m.Path
			go func() {
				time.Sleep(200 * time.Millisecond)
				f.mu.Lock()
				dismissed, res := act()
				f.mu.Unlock()
				f.bus.EmitValues(path, ifPrompt, "Completed", "bv", dismissed, res)
			}()
		case f.promptDelay > 0:
			path := m.Path
			go func() {
				time.Sleep(f.promptDelay)
				f.mu.Lock()
				dismissed, res := act()
				f.mu.Unlock()
				f.bus.EmitValues(path, ifPrompt, "Completed", "bv", dismissed, res)
			}()
		default:
			dismissed, res := act()
			f.bus.EmitValues(m.Path, ifPrompt, "Completed", "bv", dismissed, res)
		}
	case ifPrompt + ".Dismiss":
		f.dismissd = append(f.dismissd, m.Path)
		f.bus.ReplyValues(m, "")
	case ifCollection + ".CreateItem":
		if f.locked {
			locked()
			return
		}
		props := vs[0].(map[string]any)
		secret, err := f.open(vs[1].([]any))
		if err != nil {
			f.t.Error(err)
			f.bus.ReplyError(m, "org.freedesktop.DBus.Error.InvalidArgs")
			return
		}
		attrs := map[string]string{}
		for a, v := range props[ifItem+".Attributes"].(map[string]any) {
			attrs[a] = v.(string)
		}
		path := ""
		if vs[2].(bool) {
			for p, it := range f.items {
				if maps.Equal(it.attrs, attrs) {
					path = p
				}
			}
		}
		if path == "" {
			f.next++
			path = fmt.Sprintf("%s/i%d", fakeColl, f.next)
		}
		f.next++
		f.items[path] = &fakeItem{label: props[ifItem+".Label"].(string), attrs: attrs, secret: secret, ctype: f.lastType, mod: uint64(f.next)}
		f.bus.ReplyValues(m, "oo", path, "/")
	case ifCollection + ".SearchItems":
		want := vs[0].(map[string]any)
		paths := []string{}
	items:
		for p, it := range f.items {
			for a, v := range want {
				if it.attrs[a] != v {
					continue items
				}
			}
			paths = append(paths, p)
		}
		f.bus.ReplyValues(m, "ao", paths)
	case ifProps + ".GetAll":
		it := f.items[m.Path]
		if it == nil {
			f.bus.ReplyError(m, "org.freedesktop.Secret.Error.NoSuchObject")
			return
		}
		f.bus.ReplyValues(m, "a{sv}", map[string]any{
			"Label":      it.label,
			"Attributes": dbus.Variant{Sig: "a{ss}", Value: attrMap(it.attrs)},
			"Created":    uint64(1700000000),
			"Modified":   uint64(1700000000) + it.mod,
			"Locked":     it.locked || f.locked,
		})
	case ifItem + ".GetSecret":
		it := f.items[m.Path]
		if it == nil {
			f.bus.ReplyError(m, "org.freedesktop.Secret.Error.NoSuchObject")
			return
		}
		if it.locked || f.locked {
			locked()
			return
		}
		session := vs[0].(string)
		if f.wrongSession {
			session = "/org/freedesktop/secrets/session/other"
		}
		params, value := []byte{}, it.secret
		if f.key != nil {
			var err error
			params, value, err = encrypt(f.key, it.secret)
			if err != nil {
				f.t.Error(err)
				return
			}
			if f.badPad {
				// One block of 0x11s: a padding length above the block size.
				block, _ := aes.NewCipher(f.key)
				value = bytes.Repeat([]byte{0x11}, 16)
				cipher.NewCBCEncrypter(block, params).CryptBlocks(value, value)
			}
		}
		f.bus.ReplyValues(m, "(oayays)", []any{session, params, value, it.ctype})
	case ifItem + ".Delete":
		if it := f.items[m.Path]; it == nil {
			f.bus.ReplyError(m, "org.freedesktop.Secret.Error.NoSuchObject")
			return
		} else if it.locked || f.locked {
			locked()
			return
		}
		delete(f.items, m.Path)
		f.bus.ReplyValues(m, "o", "/")
	case ifSession + ".Close":
		f.bus.ReplyValues(m, "")
	default:
		f.bus.ReplyError(m, "org.freedesktop.DBus.Error.UnknownMethod")
	}
}

// open reads a secret struct sent by the client.
func (f *fakeService) open(st []any) ([]byte, error) {
	if st[0] != fakeSession {
		return nil, fmt.Errorf("secret for session %v", st[0])
	}
	ct := st[3]
	if ct != "text/plain" && ct != "application/octet-stream" {
		return nil, fmt.Errorf("content type %v", ct)
	}
	params, value := st[1].([]byte), st[2].([]byte)
	var secret []byte
	if f.key == nil {
		if len(params) != 0 {
			return nil, errors.New("plain secret with parameters")
		}
		secret = value
	} else {
		var err error
		if secret, err = decrypt(f.key, params, value); err != nil {
			return nil, err
		}
	}
	// KWallet's check: text must be valid UTF-8.
	if ct == "text/plain" && !utf8.Valid(secret) {
		return nil, errors.New("Secret value contains invalid UTF-8 sequences but content_type declares text encoding; use application/octet-stream for binary data")
	}
	f.lastType = ct.(string)
	return secret, nil
}

// openBus opens the Secret Service on the test bus. It is not Open, which
// would use the real Keychain on macOS.
func openBus(ctx context.Context, o *Options) (*Keyring, error) {
	return OpenAddr(ctx, os.Getenv("DBUS_SESSION_BUS_ADDRESS"), o)
}

func testCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
	t.Cleanup(cancel)
	return ctx
}

func openFake(t *testing.T, o *Options) *Keyring {
	t.Helper()
	kr, err := openBus(testCtx(t), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kr.Close() })
	return kr
}

func TestFakeRoundTrip(t *testing.T) {
	for _, plain := range []bool{false, true} {
		t.Run(fmt.Sprint("plain=", plain), func(t *testing.T) {
			f := newFake(t, nil)
			ctx := testCtx(t)
			kr := openFake(t, &Options{plainOnly: plain})
			if kr.Encrypted() == plain {
				t.Fatalf("Encrypted() = %v", kr.Encrypted())
			}
			if err := kr.SetPassword(ctx, "svc", "ada", "hunter2"); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			var stored []byte
			for _, it := range f.items {
				stored = it.secret
			}
			f.mu.Unlock()
			if string(stored) != "hunter2" {
				t.Fatalf("service got %q", stored)
			}
			if err := kr.SetPassword(ctx, "svc", "ada", "second"); err != nil {
				t.Fatal(err)
			}
			if pw, err := kr.GetPassword(ctx, "svc", "ada"); pw != "second" || err != nil {
				t.Fatalf("GetPassword = %q, %v", pw, err)
			}
			items, err := kr.Search(ctx, map[string]string{"service": "svc"})
			if err != nil || len(items) != 1 {
				t.Fatalf("Search: %v %v", items, err)
			}
			if it := items[0]; it.Label != "Password for 'ada' on 'svc'" || it.Attributes["username"] != "ada" || it.Created.Unix() != 1700000000 || it.Locked {
				t.Errorf("item %+v", it)
			}
			if _, err := kr.Delete(ctx, nil); err == nil {
				t.Error("Delete with no attributes was allowed")
			}
			if err := kr.DeletePassword(ctx, "svc", "ada"); err != nil {
				t.Fatal(err)
			}
			if _, err := kr.GetPassword(ctx, "svc", "ada"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("after delete: %v", err)
			}
			if err := kr.DeletePassword(ctx, "svc", "ada"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("second delete: %v", err)
			}
			kr.Close()
			if f.called("Close") != 1 {
				t.Error("session not closed")
			}
			if err := kr.SetPassword(ctx, "svc", "ada", "x"); !errors.Is(err, ErrClosed) {
				t.Errorf("after Close: %v", err)
			}
		})
	}
}

// TestFakeBinary stores secrets that are not valid UTF-8 (KWallet refuses
// those declared as text) and reads them back unchanged.
func TestFakeBinary(t *testing.T) {
	for _, plain := range []bool{false, true} {
		t.Run(fmt.Sprint("plain=", plain), func(t *testing.T) {
			f := newFake(t, nil)
			ctx := testCtx(t)
			kr := openFake(t, &Options{plainOnly: plain})
			cases := []struct {
				secret []byte
				ctype  string
			}{
				{[]byte{}, "text/plain"},
				{[]byte("h\u00e9llo"), "text/plain"},
				{[]byte{0xff}, "application/octet-stream"},
				{[]byte{1, 0, 0xff, 0xfe, 'a'}, "application/octet-stream"},
				{bytes.Repeat([]byte{0xc3}, 33), "application/octet-stream"},
			}
			for i, c := range cases {
				attrs := map[string]string{"service": "bin", "n": fmt.Sprint(i)}
				if err := kr.Set(ctx, "bin", attrs, c.secret); err != nil {
					t.Fatalf("Set %d: %v", i, err)
				}
				f.mu.Lock()
				got := f.lastType
				f.mu.Unlock()
				if got != c.ctype {
					t.Errorf("case %d: content type %q, want %q", i, got, c.ctype)
				}
				back, err := kr.Get(ctx, attrs)
				if err != nil || !bytes.Equal(back, c.secret) {
					t.Errorf("Get %d: %x, %v", i, back, err)
				}
			}
		})
	}
}

func TestFakeNewest(t *testing.T) {
	f := newFake(t, nil)
	ctx := testCtx(t)
	kr := openFake(t, nil)
	// Two items both match {"k": "v"}; Get takes the newer.
	if err := kr.Set(ctx, "a", map[string]string{"k": "v", "n": "1"}, []byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := kr.Set(ctx, "b", map[string]string{"k": "v", "n": "2"}, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if got, err := kr.Get(ctx, map[string]string{"k": "v"}); string(got) != "new" || err != nil {
		t.Fatalf("Get = %q, %v", got, err)
	}
	if n, err := kr.Delete(ctx, map[string]string{"k": "v"}); n != 2 || err != nil {
		t.Fatalf("Delete = %d, %v", n, err)
	}
	f.mu.Lock()
	left := len(f.items)
	f.mu.Unlock()
	if left != 0 {
		t.Fatal("items left")
	}
}

func TestFakeCreateCollection(t *testing.T) {
	f := newFake(t, func(f *fakeService) { f.noAlias = true })
	ctx := testCtx(t)
	kr := openFake(t, &Options{Window: "wayland:abc"})
	if err := kr.SetPassword(ctx, "svc", "ada", "pw"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.created || f.window != "wayland:abc" || len(f.items) != 1 {
		t.Fatalf("created %v, window %q, %d items", f.created, f.window, len(f.items))
	}
	for p := range f.items {
		if !strings.HasPrefix(p, fakeColl+"/") {
			t.Fatalf("item %s", p)
		}
	}
}

func TestFakeDismiss(t *testing.T) {
	newFake(t, func(f *fakeService) { f.noAlias, f.dismiss = true, true })
	kr := openFake(t, nil)
	if err := kr.SetPassword(testCtx(t), "svc", "ada", "pw"); !errors.Is(err, ErrDismissed) {
		t.Fatalf("got %v", err)
	}
}

func TestFakePromptTimeout(t *testing.T) {
	f := newFake(t, func(f *fakeService) { f.noAlias, f.hang = true, true })
	kr := openFake(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := kr.SetPassword(ctx, "svc", "ada", "pw"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.dismissd) != 1 {
		t.Fatalf("prompt not dismissed: %v", f.dismissd)
	}
}

// A Completed signal from another client must not answer a prompt.
func TestFakeSpoofedPrompt(t *testing.T) {
	f := newFake(t, func(f *fakeService) { f.noAlias, f.spoof = true, true })
	kr := openFake(t, nil)
	if err := kr.SetPassword(testCtx(t), "svc", "ada", "pw"); err != nil {
		t.Fatal(err)
	}
	if kr.collPath != fakeColl {
		t.Fatalf("collection %q", kr.collPath)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.items) != 1 {
		t.Fatal("item not stored")
	}
}

func TestFakeLocked(t *testing.T) {
	f := newFake(t, func(f *fakeService) { f.locked = true })
	ctx := testCtx(t)
	kr := openFake(t, nil)
	if err := kr.SetPassword(ctx, "svc", "ada", "pw"); err != nil {
		t.Fatal(err)
	}
	if f.called("Unlock") != 1 {
		t.Fatalf("%d unlocks", f.called("Unlock"))
	}
	// Lock it again: GetAll reports it, and Get unlocks first.
	f.mu.Lock()
	f.locked = true
	f.mu.Unlock()
	if pw, err := kr.GetPassword(ctx, "svc", "ada"); pw != "pw" || err != nil {
		t.Fatalf("GetPassword = %q, %v", pw, err)
	}
	// Delete of a locked item unlocks too.
	f.mu.Lock()
	f.locked = true
	f.mu.Unlock()
	if err := kr.DeletePassword(ctx, "svc", "ada"); err != nil {
		t.Fatal(err)
	}
	if f.called("Unlock") != 3 {
		t.Fatalf("%d unlocks", f.called("Unlock"))
	}
}

func TestFakeNoEncryption(t *testing.T) {
	newFake(t, func(f *fakeService) { f.noDH = true })
	kr := openFake(t, nil)
	if kr.Encrypted() {
		t.Fatal("encrypted")
	}
	ctx := testCtx(t)
	if err := kr.SetPassword(ctx, "svc", "ada", "pw"); err != nil {
		t.Fatal(err)
	}
	if pw, err := kr.GetPassword(ctx, "svc", "ada"); pw != "pw" || err != nil {
		t.Fatalf("GetPassword = %q, %v", pw, err)
	}
	if _, err := openBus(ctx, &Options{RequireEncryption: true}); !errors.Is(err, ErrPlain) {
		t.Fatalf("RequireEncryption: %v", err)
	}
}

func TestFakeHostile(t *testing.T) {
	t.Run("degenerate key", func(t *testing.T) {
		newFake(t, func(f *fakeService) { f.badPub = true })
		if _, err := openBus(testCtx(t), nil); err == nil || !strings.Contains(err.Error(), "degenerate") {
			t.Fatalf("got %v", err)
		}
	})
	for _, c := range []struct {
		name  string
		setup func(*fakeService)
		want  string
	}{
		{"bad padding", func(f *fakeService) { f.badPad = true }, "bad encrypted secret"},
		{"wrong session", func(f *fakeService) { f.wrongSession = true }, "another session"},
	} {
		t.Run(c.name, func(t *testing.T) {
			newFake(t, c.setup)
			ctx := testCtx(t)
			kr := openFake(t, nil)
			if err := kr.SetPassword(ctx, "svc", "ada", "pw"); err != nil {
				t.Fatal(err)
			}
			if _, err := kr.GetPassword(ctx, "svc", "ada"); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestUnavailable(t *testing.T) {
	startBus(t)
	if _, err := openBus(testCtx(t), nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no service: %v", err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "none"))
	if _, err := openBus(testCtx(t), nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no bus: %v", err)
	}
}

// Concurrent use shares one connection and session.
func TestFakeConcurrent(t *testing.T) {
	newFake(t, nil)
	ctx := testCtx(t)
	kr := openFake(t, nil)
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			user := fmt.Sprint("u", i)
			if err := kr.SetPassword(ctx, "svc", user, user+"pw"); err != nil {
				errs <- err
				return
			}
			if pw, err := kr.GetPassword(ctx, "svc", user); pw != user+"pw" || err != nil {
				errs <- fmt.Errorf("%s: %q %v", user, pw, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	items, _ := kr.Search(ctx, map[string]string{"service": "svc"})
	var users []string
	for _, it := range items {
		users = append(users, it.Attributes["username"])
	}
	if slices.Sort(users); len(users) != 16 {
		t.Fatalf("users %v", users)
	}
}

// TestCallTimeout checks Options.CallTimeout (#196): a call whose
// context has no deadline is bounded by it, so a service that never
// answers gives DeadlineExceeded instead of hanging.
func TestCallTimeout(t *testing.T) {
	newFake(t, func(f *fakeService) { f.silent = ifCollection + ".SearchItems" })
	kr := openFake(t, &Options{CallTimeout: 50 * time.Millisecond})
	if _, err := kr.GetPassword(context.Background(), "svc", "ada"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

// TestCallTimeoutCallerDeadline checks that a deadline the caller set
// replaces CallTimeout: with a CallTimeout too short for any round trip,
// calls under the caller's own deadline still succeed. (Whether the
// nanosecond bound wins without a deadline is a race with the reply, so
// TestCallTimeout checks the bound with a service that never answers.)
func TestCallTimeoutCallerDeadline(t *testing.T) {
	newFake(t, nil)
	kr := openFake(t, &Options{CallTimeout: time.Nanosecond})
	ctx := testCtx(t)
	if err := kr.SetPassword(ctx, "svc", "ada", "pw"); err != nil {
		t.Fatal(err)
	}
	if pw, err := kr.GetPassword(ctx, "svc", "ada"); err != nil || pw != "pw" {
		t.Fatalf("got %q, %v", pw, err)
	}
}

// TestBound checks which deadline bound gives a call, without waiting.
func TestBound(t *testing.T) {
	far := time.Now().Add(time.Hour)
	withDeadline, cancel := context.WithDeadline(context.Background(), far)
	defer cancel()
	for _, c := range []struct {
		name    string
		ctx     context.Context
		timeout time.Duration
		want    time.Duration // 0: no deadline; -1: the caller's
	}{
		{"zero is the default", context.Background(), 0, DefaultCallTimeout},
		{"negative is no bound", context.Background(), -1, 0},
		{"set", context.Background(), time.Minute, time.Minute},
		{"caller's kept", withDeadline, time.Minute, -1},
		{"caller's kept, zero", withDeadline, 0, -1},
	} {
		before := time.Now()
		ctx, cancel := bound(c.ctx, c.timeout)
		dl, ok := ctx.Deadline()
		cancel()
		switch {
		case c.want == 0:
			if ok {
				t.Errorf("%s: deadline %v", c.name, dl)
			}
		case c.want < 0:
			if !dl.Equal(far) {
				t.Errorf("%s: deadline %v, want %v", c.name, dl, far)
			}
		default:
			if !ok || dl.Before(before.Add(c.want)) || dl.After(time.Now().Add(c.want)) {
				t.Errorf("%s: deadline %v (%v), want %v from now", c.name, dl, ok, c.want)
			}
		}
	}
}

// TestCallTimeoutPromptExempt checks that CallTimeout does not bound the
// wait for the user at a prompt (#196): a create prompt that completes
// well after CallTimeout still succeeds under context.Background(). It
// would fail if the bound moved from each request to the whole method.
func TestCallTimeoutPromptExempt(t *testing.T) {
	timeout := testutil.Scale(250 * time.Millisecond)
	newFake(t, func(f *fakeService) { f.noAlias, f.promptDelay = true, 3*timeout })
	kr := openFake(t, &Options{CallTimeout: timeout})
	start := time.Now()
	if err := kr.SetPassword(context.Background(), "svc", "ada", "pw"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 3*timeout {
		t.Fatalf("returned after %v, before the prompt completed", d)
	}
	if pw, err := kr.GetPassword(testCtx(t), "svc", "ada"); err != nil || pw != "pw" {
		t.Fatalf("got %q, %v", pw, err)
	}
}

// TestNilOptionsDefaultBound checks that nil options bound each request
// by DefaultCallTimeout (#222, API.md: zero is the default, and the
// default is safe), so a context without a deadline gets one.
func TestNilOptionsDefaultBound(t *testing.T) {
	newFake(t, nil)
	kr := openFake(t, nil)
	before := time.Now()
	ctx, cancel := bound(context.Background(), kr.opts.CallTimeout)
	defer cancel()
	dl, ok := ctx.Deadline()
	if !ok || dl.Before(before.Add(DefaultCallTimeout)) || dl.After(time.Now().Add(DefaultCallTimeout)) {
		t.Fatalf("nil options gave deadline %v (%v), want %v from now", dl, ok, DefaultCallTimeout)
	}
}
