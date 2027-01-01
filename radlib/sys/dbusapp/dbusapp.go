// Package dbusapp lets the desktop start a program, open files with it and
// run its actions over D-Bus. It serves org.freedesktop.Application, the
// interface that the Desktop Entry Specification describes under D-Bus
// Activation
// (https://specifications.freedesktop.org/desktop-entry-spec/latest/dbus.html),
// on the session bus with sys/dbus.
//
// The desktop calls the running program instead of starting a second one,
// and gives it the activation token with which a Wayland compositor lets
// its window come to the front:
//
//	app, err := dbusapp.Serve(ctx, "org.example.Viewer", &dbusapp.Options{
//		OnActivate: func(p dbusapp.Platform) { showWindow(p.ActivationToken) },
//		OnOpen: func(uris []string, p dbusapp.Platform) {
//			openFiles(uris)
//			showWindow(p.ActivationToken)
//		},
//		OnAction: func(name string, params []any, p dbusapp.Platform) {
//			runAction(name) // "new-window"
//		},
//	})
//	if errors.Is(err, dbusapp.ErrNameTaken) {
//		// The program runs already.
//	}
//	if err != nil { ... }
//	defer app.Close()
//
// # What has to be installed
//
// The program's ID is its bus name and the name of its two files. The
// desktop entry, applications/org.example.Viewer.desktop, says that the
// program has the interface (encoding/desktopentry writes such files):
//
//	[Desktop Entry]
//	Type=Application
//	Name=Viewer
//	Exec=viewer %U
//	DBusActivatable=true
//	Actions=new-window;
//
//	[Desktop Action new-window]
//	Name=New Window
//	Exec=viewer --new-window
//
// The service file, dbus-1/services/org.example.Viewer.service, tells the
// bus how to start it when it isn't running:
//
//	[D-BUS Service]
//	Name=org.example.Viewer
//	Exec=/usr/bin/viewer --background
//
// Both folders are in /usr/share or ~/.local/share. A program that the bus
// starts should show no window by itself: what to do comes as a call right
// after Serve has claimed the name. The bus waits only so long for that, so
// call Serve early. A desktop that doesn't know D-Bus activation uses the
// Exec lines, so the program has to understand these too; app/instance
// hands such a start to the copy that already runs, on every system.
//
// # Status
//
// Experimental: new in 1.3. Tested against dbus-daemon, started by GLib's
// gapplication and KDE Frameworks 5's kstart5, both with the program
// running and not. Not tried on a desktop, with a newer KDE or on BSD. There
// is no session bus to serve on under Windows and macOS: Serve returns
// ErrUnavailable.
package dbusapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// closeTimeout bounds giving the name back: a bus that hangs must not hold
// up the end of the program.
const closeTimeout = 2 * time.Second

// Interface is the D-Bus interface that Serve serves.
const Interface = "org.freedesktop.Application"

// Errors returned by Serve.
var (
	// ErrUnavailable means there is no session bus to connect to, as on
	// macOS and Windows or in a session without D-Bus.
	ErrUnavailable = errors.New("dbusapp: no session bus")
	// ErrNameTaken means that another connection owns the program's bus
	// name: most often the program runs already.
	ErrNameTaken = errors.New("dbusapp: bus name already taken")
	// ErrInvalidID means the ID is not a valid bus name: two or more
	// elements of letters, digits, '_' and '-', separated by dots, none
	// starting with a digit, and 255 bytes at most.
	ErrInvalidID = errors.New("dbusapp: invalid program ID")
)

// Platform is what the desktop tells about the user's click that led to a
// call.
type Platform struct {
	// ActivationToken lets a window come to the front: an xdg-activation
	// token on Wayland, a startup notification ID on X11. RadUI's
	// Window.Activate takes either. It is valid once and for a short time.
	// Empty when the caller sent none.
	ActivationToken string
	// Data is all of the call's platform data, by its D-Bus names, with
	// values of sys/dbus's Go types.
	Data map[string]any
}

// Options say what the program does when it is called. A call whose
// function is nil gets a NotSupported error.
//
// The functions run one at a time on the bus connection's handler
// goroutine (see dbus.Client) and the caller waits for them, so they should
// return quickly, for example by posting the work to the program's own
// loop. They can run before Serve returns.
type Options struct {
	// OnActivate is called when the user starts the program, without a
	// file: show its window, or a new one.
	OnActivate func(p Platform)
	// OnOpen is called to open uris, which are URIs (file:///...), not
	// paths. There is at least one.
	OnOpen func(uris []string, p Platform)
	// OnAction is called for an action of the desktop entry (its Actions
	// line), or one that a notification names. params holds the action's
	// parameter if it has one, which those of a desktop entry don't.
	OnAction func(name string, params []any, p Platform)
	// Bus is the session bus connection to use, for a program that already
	// has one. Nil connects a new one, which Close closes; a given Bus
	// stays the caller's to close, after App.Close.
	Bus *dbus.Client
}

// App is a program that the desktop can call. Its methods are safe for
// concurrent use.
type App struct {
	bus      *dbus.Client
	id       string
	ownBus   bool // connected by Serve
	ownName  bool // claimed by Serve, not by the caller before
	closing  sync.Once
	closeErr error
}

// Serve connects to the session bus (or uses o.Bus), exports the interface
// and claims id, such as "org.example.Viewer", as the bus name. ctx bounds
// connecting and claiming the name. A name that o.Bus already owns is fine,
// and stays owned after Close. Serve copies o.
//
// Errors: ErrInvalidID, ErrUnavailable (wrapping the connection error),
// ErrNameTaken, or an error from the bus.
func Serve(ctx context.Context, id string, o *Options) (*App, error) {
	if !validID(id) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	var opts Options
	if o != nil {
		opts = *o
	}
	a := &App{bus: opts.Bus, id: id}
	if a.bus == nil {
		bus, err := dbus.SessionClientContext(ctx)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		a.bus, a.ownBus = bus, true
	}
	// Exported first: the bus passes on the calls it holds for a program
	// that it started as soon as the name is claimed.
	a.bus.Export(ObjectPath(id), Interface, opts.iface())
	r, err := a.bus.RequestName(ctx, id, dbus.NameFlagDoNotQueue)
	switch {
	case err != nil:
		err = fmt.Errorf("dbusapp: request name: %w", err)
	case r == dbus.NameReplyPrimaryOwner:
		a.ownName = true
	case r != dbus.NameReplyAlreadyOwner:
		err = ErrNameTaken
	}
	if err != nil {
		a.bus.Export(ObjectPath(id), Interface, nil)
		if a.ownBus {
			a.bus.Close()
		}
		return nil, err
	}
	return a, nil
}

// Close releases the bus name and stops serving calls. It closes the bus
// connection unless it came from Options.Bus. The next start through the
// desktop then starts the program again. Calling Close again returns the
// same result.
func (a *App) Close() error {
	a.closing.Do(func() {
		// The name goes first, so that no call finds it without the object,
		// and it is free when Close returns: the bus takes a moment to see
		// that a connection has ended.
		if a.ownName {
			ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
			defer cancel()
			a.closeErr = a.bus.ReleaseName(ctx, a.id)
		}
		if a.ownBus {
			a.closeErr = a.bus.Close()
			return
		}
		a.bus.Export(ObjectPath(a.id), Interface, nil)
	})
	return a.closeErr
}

// ObjectPath returns the path of the object that a program with the given
// ID serves the interface on: "/org/example/My_App" for "org.example.My-App".
func ObjectPath(id string) string {
	return "/" + strings.NewReplacer(".", "/", "-", "_").Replace(id)
}

func (o *Options) iface() *dbus.Interface {
	unsupported := func(method string) error {
		return &dbus.CallError{Name: "org.freedesktop.DBus.Error.NotSupported", Message: "this program does not support " + method}
	}
	// The Client has checked the arguments against In.
	return &dbus.Interface{Methods: map[string]dbus.Method{
		"Activate": {In: "a{sv}", Call: func(_ *dbus.Message, args []any) ([]any, error) {
			if o.OnActivate == nil {
				return nil, unsupported("Activate")
			}
			o.OnActivate(platform(args[0]))
			return nil, nil
		}},
		"Open": {In: "asa{sv}", Call: func(_ *dbus.Message, args []any) ([]any, error) {
			if o.OnOpen == nil {
				return nil, unsupported("Open")
			}
			uris, _ := args[0].([]string)
			if len(uris) == 0 {
				return nil, &dbus.CallError{Name: "org.freedesktop.DBus.Error.InvalidArgs", Message: "no URIs to open"}
			}
			o.OnOpen(uris, platform(args[1]))
			return nil, nil
		}},
		"ActivateAction": {In: "sava{sv}", Call: func(_ *dbus.Message, args []any) ([]any, error) {
			if o.OnAction == nil {
				return nil, unsupported("ActivateAction")
			}
			name, _ := args[0].(string)
			params, _ := args[1].([]any)
			o.OnAction(name, params, platform(args[2]))
			return nil, nil
		}},
	}}
}

// platform reads a call's platform data. A caller on Wayland sends
// activation-token, and often the same in desktop-startup-id, which is all
// that callers on X11 and older ones send. KDE sends that one as bytes (ay),
// where the specification has a string.
func platform(v any) Platform {
	data, _ := v.(map[string]any)
	p := Platform{Data: data}
	for _, key := range []string{"activation-token", "desktop-startup-id"} {
		switch v := data[key].(type) {
		case string:
			p.ActivationToken = v
		case []byte:
			p.ActivationToken = string(v)
		}
		if p.ActivationToken != "" {
			break
		}
	}
	return p
}

func validID(id string) bool {
	if len(id) > 255 || !strings.Contains(id, ".") {
		return false
	}
	for e := range strings.SplitSeq(id, ".") {
		if e == "" || e[0] >= '0' && e[0] <= '9' {
			return false
		}
		for _, c := range []byte(e) {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
				return false
			}
		}
	}
	return true
}
