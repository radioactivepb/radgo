package shellenv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const (
	login1        = "org.freedesktop.login1"
	login1Path    = "/org/freedesktop/login1"
	systemdName   = "org.freedesktop.systemd1"
	systemdPath   = "/org/freedesktop/systemd1"
	systemdIface  = "org.freedesktop.systemd1.Manager"
	noSuchUser    = "org.freedesktop.login1.NoSuchUser"
	noSuchSession = "org.freedesktop.login1.NoSuchSession"

	sessionTimeout = 10 * time.Second
)

// graphicalSession is what logind says about the session a user's windows
// go to.
type graphicalSession struct {
	runtimeDir string
	kind       string // "x11" or "wayland"
}

func sessionEnviron(ctx context.Context) ([]string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, sessionTimeout)
		defer cancel()
	}
	fail := func(err error) ([]string, error) {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("shellenv: session environment: %w", err)
	}
	s, err := findSession(ctx, os.Getuid())
	if errors.Is(err, ErrNoSession) {
		return nil, ErrNoSession
	}
	if err != nil {
		return fail(err)
	}
	all, busAddress, err := managerEnvironment(ctx, s.runtimeDir)
	if err != nil {
		return fail(err)
	}

	values := map[string]string{}
	for _, kv := range all {
		if name, value, ok := strings.Cut(kv, "="); ok {
			values[name] = value
		}
	}
	// logind has the session before the desktop has told the manager where
	// its display is. Half of the variables are worse than none.
	if values["DISPLAY"] == "" && (s.kind == "x11" || values["WAYLAND_DISPLAY"] == "") {
		return nil, fmt.Errorf("shellenv: session environment: the desktop has not told systemd its display: %w", ErrNoSession)
	}
	// The manager outlives sessions: an earlier one's type and Wayland
	// socket may still be there.
	values["XDG_SESSION_TYPE"] = s.kind
	if s.kind == "x11" {
		delete(values, "WAYLAND_DISPLAY")
	}
	// What is certain, should the manager not have been told.
	for name, value := range map[string]string{
		"XDG_RUNTIME_DIR":          s.runtimeDir,
		"DBUS_SESSION_BUS_ADDRESS": busAddress,
	} {
		if _, ok := values[name]; !ok && value != "" {
			values[name] = value
		}
	}
	var env []string
	for _, name := range SessionVariables() {
		if v, ok := values[name]; ok {
			env = append(env, name+"="+v)
		}
	}
	return env, nil
}

// unavailable reports that the service asked is not there.
func unavailable(err error) bool {
	var ce *dbus.CallError
	return dbus.NoService(err) || errors.As(err, &ce) && strings.HasPrefix(ce.Name, "org.freedesktop.DBus.Error.Spawn.")
}

// gone reports that a user or session is not, or no longer, there.
func gone(err error) bool {
	var ce *dbus.CallError
	return errors.As(err, &ce) && slices.Contains([]string{noSuchUser, noSuchSession, dbus.ErrNameUnknownObject}, ce.Name)
}

// findSession asks logind for uid's display session.
func findSession(ctx context.Context, uid int) (graphicalSession, error) {
	var s graphicalSession
	bus, err := dbus.SystemClientContext(ctx)
	if err != nil {
		return s, fmt.Errorf("no system bus (%w): %w", errors.ErrUnsupported, err)
	}
	defer bus.Close()
	// A missing user or session is no session; a missing logind is another
	// matter.
	classify := func(err error) error {
		switch {
		case gone(err):
			return ErrNoSession
		case unavailable(err):
			return fmt.Errorf("no logind (%w): %w", errors.ErrUnsupported, err)
		}
		return err
	}
	out, err := bus.Call(ctx, login1, login1Path, login1+".Manager", "GetUser", "u", uint32(uid))
	if err != nil {
		var ce *dbus.CallError
		if errors.As(err, &ce) && ce.Name == noSuchUser {
			return s, ErrNoSession
		}
		if unavailable(err) {
			return s, fmt.Errorf("no logind (%w): %w", errors.ErrUnsupported, err)
		}
		return s, err
	}
	var userPath string
	if len(out) == 1 {
		userPath, _ = out[0].(string)
	}
	if userPath == "" {
		return s, errors.New("logind: unexpected reply to GetUser")
	}
	user, err := bus.GetAllProperties(ctx, login1, userPath, login1+".User")
	if err != nil {
		return s, classify(err)
	}
	var sessionPath string
	if display, ok := user["Display"].([]any); ok && len(display) == 2 {
		if id, _ := display[0].(string); id != "" {
			sessionPath, _ = display[1].(string)
		}
	}
	if sessionPath == "" {
		return s, ErrNoSession
	}
	session, err := bus.GetAllProperties(ctx, login1, sessionPath, login1+".Session")
	if err != nil {
		return s, classify(err)
	}
	s.kind, _ = session["Type"].(string)
	// The user manager, and its variables, outlive a session.
	if state, _ := session["State"].(string); state == "closing" || s.kind != "x11" && s.kind != "wayland" {
		return s, ErrNoSession
	}
	if s.runtimeDir, _ = user["RuntimePath"].(string); s.runtimeDir == "" {
		s.runtimeDir = "/run/user/" + strconv.Itoa(uid)
	}
	return s, nil
}

// managerEnvironment reads the systemd user manager's environment. It asks
// on the user's own bus first, as the caller's DBUS_SESSION_BUS_ADDRESS may
// name a private one, and returns the address of the bus that answered.
func managerEnvironment(ctx context.Context, runtimeDir string) (env []string, busAddress string, err error) {
	socket := runtimeDir + "/bus"
	env, err = askManager(ctx, "unix", socket)
	if err == nil {
		return env, "unix:path=" + socket, nil
	}
	if ctx.Err() == nil {
		if network, addr, e := dbus.SessionBusAddress(); e == nil {
			if env, e = askManager(ctx, network, addr); e == nil {
				return env, os.Getenv("DBUS_SESSION_BUS_ADDRESS"), nil
			}
		}
	}
	return nil, "", fmt.Errorf("no systemd user manager (%w): %w", errors.ErrUnsupported, err)
}

func askManager(ctx context.Context, network, addr string) ([]string, error) {
	conn, err := dbus.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	bus := dbus.NewClient(conn)
	defer bus.Close()
	v, err := bus.GetProperty(ctx, systemdName, systemdPath, systemdIface, "Environment")
	if err != nil {
		return nil, err
	}
	env, ok := v.([]string)
	if !ok {
		return nil, fmt.Errorf("systemd: Environment is a %T", v)
	}
	return env, nil
}
