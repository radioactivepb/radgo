// Package keyring stores secrets in the desktop's keyring through the
// freedesktop.org Secret Service API (GNOME Keyring, KWallet, KeePassXC and
// others), over D-Bus.
//
//	kr, err := keyring.Open(ctx, nil)
//	if err != nil { ... } // errors.Is(err, keyring.ErrUnavailable): no keyring service
//	defer kr.Close()
//	err = kr.SetPassword(ctx, "myapp", "ada", "hunter2")
//	pw, err := kr.GetPassword(ctx, "myapp", "ada")
//
// Items are found by attributes, string pairs that are not secret.
// SetPassword and GetPassword use the attributes "service" and "username",
// as the go-keyring and Python keyring libraries do, so passwords stored by
// those are found too; Set, Get, Search and Delete take any attributes.
//
// # Security
//
// Secrets cross the bus encrypted when the service supports it (every
// common one does): Open negotiates "dh-ietf1024-sha256-aes128-cbc-pkcs7"
// and, like libsecret, falls back to the "plain" algorithm only if the
// service refuses it. Set Options.RequireEncryption to refuse plain
// sessions. The bus is local and only processes of the same user can read
// it, so plain sessions expose secrets to nothing that could not already
// read the keyring through the same API.
//
// A locked collection or item is unlocked when needed, which may show the
// desktop's password prompt; Options.Window names the window to attach it
// to, and the context bounds how long to wait for the user. A dismissed
// prompt gives ErrDismissed.
//
// # Timeouts
//
// A deadline on the context a method is given bounds the whole method.
// With a context that has no deadline, such as context.Background(),
// each request to the service is bounded by Options.CallTimeout, which
// defaults to DefaultCallTimeout (25 seconds), so a stuck service gives
// context.DeadlineExceeded instead of hanging. The bound is per request:
// one Get or Set makes several requests, so a slow but live service can
// make a method take several times CallTimeout. A deadline on the context
// replaces CallTimeout, longer or shorter. A negative CallTimeout turns
// the bound off. The wait for the user at a prompt is bounded only by the
// context.
//
// # macOS
//
// On macOS, Open uses the login Keychain's generic passwords through
// Security.framework instead (called without cgo through sys/ffi; Options
// are ignored, and OpenAddr still reaches a Secret Service). The Keychain
// has fixed attributes, so only "service" and "username" can be used, Set
// needs "service", and Item.Path is empty. The Keychain itself asks the
// user when an application not on an item's access list reads it;
// cancelling gives ErrDismissed. Tested on macOS 27 (arm64) against the
// login keychain.
//
// # Windows
//
// On Windows, Open uses the Credential Manager's generic credentials
// (CredWriteW and friends; Options are ignored, and OpenAddr still
// reaches a Secret Service). As on macOS only "service" and "username"
// can be used and Set needs "service". An item is stored as go-keyring
// stores it: target name service + ":" + username, user name username,
// the secret as raw bytes, kept for the local machine. So passwords that
// go-keyring stored are found, and the reverse. Python keyring's layout
// (target name service, UTF-16 secret) is not read. Item.Label is the
// credential's comment, cut to 255 UTF-16 units; Item.Modified is when it
// was last written; Created is zero, Locked false and Path empty. A secret
// over 2560 bytes gives ErrTooLarge. A session with no credential store
// (some service sessions) gives ErrUnavailable. Because the target name
// joins service and username with ":", service "a" with username "b:c"
// and service "a:b" with username "c" share one credential; the stored
// user name tells them apart when reading, and setting one while the
// other exists fails instead of replacing it. Set also fails rather than
// replace a generic credential with the same target name that another
// program stored for another user name. The Credential Manager
// compares target names without regard to case, so "service" and
// "username" match that way too on Windows: setting ("MyApp", "Ada")
// replaces ("myapp", "ada").
//
// Elsewhere, Open returns ErrUnavailable where there is no Secret
// Service.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). The Windows backend is new in 0.3; saving and
// deleting a secret was checked by a script on a real Windows 11 PC.
package keyring

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const (
	busName      = "org.freedesktop.secrets"
	servicePath  = "/org/freedesktop/secrets"
	ifService    = "org.freedesktop.Secret.Service"
	ifCollection = "org.freedesktop.Secret.Collection"
	ifItem       = "org.freedesktop.Secret.Item"
	ifSession    = "org.freedesktop.Secret.Session"
	ifPrompt     = "org.freedesktop.Secret.Prompt"
	ifProps      = "org.freedesktop.DBus.Properties"
	noPrompt     = "/"
)

var (
	// ErrUnavailable means there is no session bus or no Secret Service on it.
	ErrUnavailable = errors.New("keyring: no Secret Service")
	// ErrNotFound means no item has the attributes.
	ErrNotFound = errors.New("keyring: secret not found")
	// ErrDismissed means the user dismissed an unlock or create prompt.
	ErrDismissed = errors.New("keyring: prompt dismissed")
	// ErrClosed is returned after Close.
	ErrClosed = errors.New("keyring: closed")
	// ErrPlain is returned by Open when RequireEncryption is set and the
	// service supports only plain sessions.
	ErrPlain = errors.New("keyring: the service does not support encrypted sessions")
	// ErrTooLarge is returned by Set and SetPassword when the secret is
	// larger than the platform keyring stores: 2560 bytes in the Windows
	// Credential Manager (CRED_MAX_CREDENTIAL_BLOB_SIZE). Other backends
	// never return it.
	ErrTooLarge = errors.New("keyring: secret too large for this keyring")
)

// Error is an error the service returned.
type Error struct {
	Name    string // such as org.freedesktop.Secret.Error.IsLocked
	Message string
}

// Error returns the error message.
func (e *Error) Error() string {
	if e.Message != "" {
		return "keyring: " + e.Name + ": " + e.Message
	}
	return "keyring: " + e.Name
}

// DefaultCallTimeout is the bound a zero Options.CallTimeout (or nil
// Options) gives each request to the service: 25 seconds, the reply
// timeout libdbus and GDBus (and so libsecret) use.
const DefaultCallTimeout = 25 * time.Second

// Options configure Open.
type Options struct {
	// Collection is the alias of the collection to use; "" means
	// "default", the user's login keyring. It is created if missing.
	Collection string
	// Window identifies the application window that prompts belong to,
	// as the service expects it ("x11:<hex id>" or "wayland:<handle>"),
	// or "".
	Window string
	// RequireEncryption refuses services that only offer plain sessions.
	RequireEncryption bool
	// CallTimeout bounds each request to the service when the context a
	// method was given has no deadline, so a call with
	// context.Background() cannot hang on a stuck service. The bound is
	// per request, not per method: a method that makes several requests
	// can take longer. It never shortens or lengthens a deadline the
	// caller set, and it does not bound the wait for the user to answer
	// an unlock or create prompt, which only the caller's context does.
	// Zero means DefaultCallTimeout (25 s); negative means no bound. It
	// has no effect on the macOS Keychain, whose calls do not take a
	// context.
	CallTimeout time.Duration

	plainOnly bool // tests: ask for a plain session
}

// Keyring is a connection to the Secret Service. It is safe for concurrent
// use.
type Keyring struct {
	native native // the macOS Keychain or Windows Credential Manager; nil for the Secret Service

	bus     *dbus.Conn
	opts    Options
	session string
	key     []byte // nil for a plain session

	mu       sync.Mutex
	replies  map[uint32]pendingReply
	prompts  map[string]chan *dbus.Message
	err      error
	done     chan struct{}
	owner    string // the service's unique bus name; replies and prompt signals must come from it
	collPath string // resolved collection, once known
}

// busDaemon is the bus's own name, the sender of its replies and errors.
const busDaemon = "org.freedesktop.DBus"

// pendingReply is a call waiting for its reply, which is taken only from
// from (or from the bus, which answers with errors such as ServiceUnknown):
// any client on the bus can send a reply with a matching serial.
type pendingReply struct {
	ch   chan *dbus.Message
	from string
}

// Open connects to the session bus and opens a session with the Secret
// Service.
func Open(ctx context.Context, o *Options) (*Keyring, error) {
	if n, err := openNative(); err != nil {
		return nil, err
	} else if n != nil {
		k := &Keyring{native: n}
		if o != nil {
			k.opts = *o
		}
		return k, nil
	}
	bus, err := dbus.Dial()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return open(ctx, bus, o)
}

// OpenAddr is Open on the bus at a D-Bus address such as
// "unix:path=/run/user/1000/bus".
func OpenAddr(ctx context.Context, address string, o *Options) (*Keyring, error) {
	network, addr, err := dbus.ParseAddress(address)
	if err != nil {
		return nil, err
	}
	bus, err := dbus.DialAddr(network, addr)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return open(ctx, bus, o)
}

func open(ctx context.Context, bus *dbus.Conn, o *Options) (*Keyring, error) {
	k := &Keyring{bus: bus, replies: map[uint32]pendingReply{},
		prompts: map[string]chan *dbus.Message{}, done: make(chan struct{})}
	if o != nil {
		k.opts = *o
	}
	if k.opts.Collection == "" {
		k.opts.Collection = "default"
	}
	go k.read()
	fail := func(err error) (*Keyring, error) {
		k.Close()
		var e *Error
		if errors.As(err, &e) && (e.Name == "org.freedesktop.DBus.Error.ServiceUnknown" ||
			e.Name == "org.freedesktop.DBus.Error.NameHasNoOwner") {
			return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		return nil, err
	}
	// Replies and prompt signals can be sent by any client on the bus:
	// only the service's own count. Learn its unique name before the first
	// call to it, starting it first if it is activatable and not running.
	getOwner := func() ([]any, error) {
		return k.call(ctx, busDaemon, "/org/freedesktop/DBus", busDaemon, "GetNameOwner", "s", busName)
	}
	vs, err := getOwner()
	if e := (*Error)(nil); errors.As(err, &e) && e.Name == "org.freedesktop.DBus.Error.NameHasNoOwner" {
		if _, err := k.call(ctx, busDaemon, "/org/freedesktop/DBus", busDaemon, "StartServiceByName", "su", busName, uint32(0)); err != nil {
			return fail(err)
		}
		vs, err = getOwner()
	}
	if err != nil {
		return fail(err)
	}
	if len(vs) != 1 || str(vs[0]) == "" {
		k.Close()
		return nil, badReply("GetNameOwner")
	}
	k.mu.Lock()
	k.owner = str(vs[0])
	k.mu.Unlock()
	if err := k.openSession(ctx); err != nil {
		return fail(err)
	}
	// Ask for the signals before any prompt can send one.
	if _, err := k.call(ctx, busDaemon, "/org/freedesktop/DBus", busDaemon, "AddMatch", "s",
		"type='signal',interface='"+ifPrompt+"',member='Completed'"); err != nil {
		k.Close()
		return nil, err
	}
	return k, nil
}

// Encrypted reports whether secrets cross the bus encrypted. It is true
// for the macOS Keychain, which is called in-process.
func (k *Keyring) Encrypted() bool { return k.native != nil || k.key != nil }

func (k *Keyring) openSession(ctx context.Context) error {
	if !k.opts.plainOnly {
		dh, err := newDHKey(randReader)
		if err != nil {
			return err
		}
		vs, err := k.call(ctx, busName, servicePath, ifService, "OpenSession", "sv", algDH, dbus.Variant{Sig: "ay", Value: dh.pub})
		if err == nil {
			if len(vs) != 2 {
				return badReply("OpenSession")
			}
			peer, ok1 := vs[0].([]byte)
			path, ok2 := vs[1].(string)
			if !ok1 || !ok2 {
				return badReply("OpenSession")
			}
			key, err := dh.sessionKey(peer)
			if err != nil {
				return err
			}
			k.session, k.key = path, key
			return nil
		}
		var e *Error
		if !errors.As(err, &e) || e.Name != "org.freedesktop.DBus.Error.NotSupported" {
			return err
		}
		if k.opts.RequireEncryption {
			return ErrPlain
		}
	}
	vs, err := k.call(ctx, busName, servicePath, ifService, "OpenSession", "sv", "plain", dbus.Variant{Sig: "s", Value: ""})
	if err != nil {
		return err
	}
	if len(vs) != 2 {
		return badReply("OpenSession")
	}
	path, ok := vs[1].(string)
	if !ok {
		return badReply("OpenSession")
	}
	k.session = path
	return nil
}

func badReply(method string) error {
	return fmt.Errorf("keyring: unexpected reply to %s", method)
}

// Close ends the session and the connection.
func (k *Keyring) Close() error {
	if k.native != nil {
		k.mu.Lock()
		k.err = ErrClosed
		k.mu.Unlock()
		return nil
	}
	k.mu.Lock()
	closed := k.err != nil
	k.mu.Unlock()
	if !closed && k.session != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		k.call(ctx, busName, k.session, ifSession, "Close", "")
		cancel()
	}
	clear(k.key)
	k.bus.Close()
	<-k.done
	return nil
}

func (k *Keyring) read() {
	defer close(k.done)
	for {
		m, err := k.bus.Read()
		if err != nil {
			k.mu.Lock()
			k.err = ErrClosed
			for s, p := range k.replies {
				close(p.ch)
				delete(k.replies, s)
			}
			for p, ch := range k.prompts {
				close(ch)
				delete(k.prompts, p)
			}
			k.mu.Unlock()
			return
		}
		// The keyring never takes file descriptors (no reply it uses has
		// type h), and any client on the bus can send them, so they are
		// closed at once rather than left to the garbage collector.
		for _, f := range m.Files {
			f.Close()
		}
		switch m.Type {
		case dbus.MethodReturn, dbus.Error:
			k.mu.Lock()
			p, ok := k.replies[m.ReplySerial]
			if ok && m.Sender != "" && (m.Sender == p.from || m.Sender == busDaemon) {
				delete(k.replies, m.ReplySerial)
			} else {
				p.ch = nil // not ours to take: a forged or stray reply
			}
			k.mu.Unlock()
			if p.ch != nil {
				p.ch <- m
			}
		case dbus.Signal:
			if m.Iface == ifPrompt && m.Member == "Completed" {
				k.mu.Lock()
				var ch chan *dbus.Message
				if m.Sender != "" && m.Sender == k.owner {
					ch = k.prompts[m.Path]
					delete(k.prompts, m.Path)
				}
				k.mu.Unlock()
				if ch != nil {
					ch <- m
				}
			}
		}
	}
}

// bound returns ctx with the CallTimeout deadline when it has none and
// timeout is not negative; zero means DefaultCallTimeout.
func bound(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok || timeout < 0 {
		return ctx, func() {}
	}
	if timeout == 0 {
		timeout = DefaultCallTimeout
	}
	return context.WithTimeout(ctx, timeout)
}

func (k *Keyring) call(ctx context.Context, dest, path, iface, member, sig string, args ...any) ([]any, error) {
	ctx, cancel := bound(ctx, k.opts.CallTimeout)
	defer cancel()
	ch := make(chan *dbus.Message, 1)
	k.mu.Lock()
	if k.err != nil {
		k.mu.Unlock()
		return nil, k.err
	}
	serial, err := k.bus.CallValues(dest, path, iface, member, sig, false, args...)
	if err != nil {
		k.mu.Unlock()
		return nil, err
	}
	from := k.owner
	if dest == busDaemon {
		from = busDaemon
	}
	k.replies[serial] = pendingReply{ch: ch, from: from}
	k.mu.Unlock()
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, ErrClosed
		}
		if m.Type == dbus.Error {
			e := &Error{Name: m.ErrorName}
			if strings.HasPrefix(m.Sig, "s") {
				e.Message = m.Decoder().Str()
			}
			return nil, e
		}
		return m.Values()
	case <-ctx.Done():
		k.mu.Lock()
		delete(k.replies, serial)
		k.mu.Unlock()
		return nil, ctx.Err()
	}
}

// prompt shows a prompt the service asked for and waits for its result.
func (k *Keyring) prompt(ctx context.Context, path string) (any, error) {
	if path == "" || path == noPrompt {
		return nil, nil
	}
	ch := make(chan *dbus.Message, 1)
	k.mu.Lock()
	k.prompts[path] = ch
	k.mu.Unlock()
	forget := func() {
		k.mu.Lock()
		delete(k.prompts, path)
		k.mu.Unlock()
	}
	if _, err := k.call(ctx, busName, path, ifPrompt, "Prompt", "s", k.opts.Window); err != nil {
		forget()
		return nil, err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, ErrClosed
		}
		vs, err := m.Values()
		if err != nil || len(vs) != 2 {
			return nil, badReply("Prompt")
		}
		if dismissed, _ := vs[0].(bool); dismissed {
			return nil, ErrDismissed
		}
		return vs[1], nil
	case <-ctx.Done():
		forget()
		dctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		k.call(dctx, busName, path, ifPrompt, "Dismiss", "")
		cancel()
		return nil, ctx.Err()
	}
}
