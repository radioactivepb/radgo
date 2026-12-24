package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/sandbox"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const (
	sdName    = "org.freedesktop.systemd1"
	sdPath    = "/org/freedesktop/systemd1"
	sdManager = "org.freedesktop.systemd1.Manager"
	sdUnit    = "org.freedesktop.systemd1.Unit"
	sdService = "org.freedesktop.systemd1.Service"
)

// Variables so tests can point the paths at a temporary folder.
var (
	systemdRunDir  = "/run/systemd/system" // exists when systemd is PID 1
	systemUnitDir  = "/etc/systemd/system"
	inFlatpak      = sandbox.Flatpak
	userUnitDirEnv = func() (string, error) {
		if d := os.Getenv("XDG_CONFIG_HOME"); strings.HasPrefix(d, "/") {
			return filepath.Join(d, "systemd", "user"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".config", "systemd", "user"), nil
	}
)

// supported reports ErrUnsupported when systemd is not running or the
// process is inside a Flatpak or Snap sandbox.
func supported() error {
	if inFlatpak() {
		return fmt.Errorf("%w (inside a Flatpak sandbox; use sys/autostart)", ErrUnsupported)
	}
	if sandbox.Snap() {
		return fmt.Errorf("%w (inside a Snap sandbox; use sys/autostart)", ErrUnsupported)
	}
	if fi, err := os.Stat(systemdRunDir); err != nil || !fi.IsDir() {
		return fmt.Errorf("%w (systemd is not running)", ErrUnsupported)
	}
	return nil
}

func unitDir(scope Scope) (string, error) {
	if scope == System {
		return systemUnitDir, nil
	}
	d, err := userUnitDirEnv()
	if err != nil {
		return "", err
	}
	if os.Geteuid() == 0 && !allowRootUserScope {
		// Root writing into a folder another user can change (sudo -E)
		// could be led through links that user plants.
		return "", fmt.Errorf("%w (User scope as root; use System)", ErrUnsupported)
	}
	return d, nil
}

// allowRootUserScope lets tests, which may run as root, use User scope.
var allowRootUserScope = false

// readOwnUnit reads a unit file: present says it exists, own that it
// carries the marker.
func readOwnUnit(path string) (present, own bool, err error) {
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		return true, false, nil // a link (systemctl link, a mask): not ours
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(path); lerr == nil {
			return true, false, nil // a dangling link
		}
		return false, false, nil
	}
	if err != nil {
		return true, false, fileErr(err)
	}
	return true, hasUnitMarker(b), nil
}

// sameFile reports whether a and b name the same existing file (the
// manager may spell the user's home another way, /var/home for /home).
func sameFile(a, b string) bool {
	fa, err := os.Stat(a)
	if err != nil {
		return false
	}
	fb, err := os.Stat(b)
	return err == nil && os.SameFile(fa, fb)
}

// fileErr maps a permission error to ErrNeedsElevation.
func fileErr(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w (%v)", ErrNeedsElevation, err)
	}
	return err
}

func install(ctx context.Context, c *Config) error {
	if err := supported(); err != nil {
		return err
	}
	if err := checkUnitConfig(c); err != nil {
		return err
	}
	if c.Scope == System && !c.AllowWritableExec {
		if err := checkExecSafe(c.Exec[0]); err != nil {
			return err
		}
	}
	dir, err := unitDir(c.Scope)
	if err != nil {
		return err
	}
	svcPath := filepath.Join(dir, c.Name+".service")
	sockPath := filepath.Join(dir, c.Name+".socket")
	oldSocket := false // a socket unit from an earlier Install
	for _, p := range []string{svcPath, sockPath} {
		present, own, err := readOwnUnit(p)
		if err != nil {
			return err
		}
		if present && !own {
			return fmt.Errorf("%w: %s", ErrExists, p)
		}
		oldSocket = present && p == sockPath
	}
	m, err := connectSystemd(ctx, c.Scope, c.Name)
	if err != nil {
		return err
	}
	defer m.close()
	// A unit of the same name elsewhere (a vendor unit in /usr/lib, a
	// runtime unit in /run) would be shadowed by ours: leave it alone.
	running := false
	for unit, own := range map[string]string{c.Name + ".service": svcPath, c.Name + ".socket": sockPath} {
		props, err := m.unitProps(ctx, unit, sdUnit)
		if err != nil {
			return err
		}
		if unit == c.Name+".service" {
			running = !isInactive(props)
		}
		if frag, _ := props["FragmentPath"].(string); frag != "" && frag != own && !sameFile(frag, own) {
			if _, err := os.Stat(frag); err == nil {
				return fmt.Errorf("%w: %s", ErrExists, frag)
			}
		}
	}

	if c.Scope == User {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fileErr(err)
		}
	}
	version := 0
	if c.Notify && c.Reload {
		if version, err = m.version(ctx); err != nil {
			return err
		}
	}
	if err := writeDefinition(svcPath, []byte(serviceUnit(c, version)), c.Scope); err != nil {
		return err
	}
	svc, sock := c.Name+".service", c.Name+".socket"
	if len(c.Listen) > 0 {
		text := socketUnit(c, false)
		if running && oldSocket {
			old, err := os.ReadFile(sockPath)
			if err != nil {
				return fileErr(err)
			}
			if socketMustReopen(string(old), text) {
				text = socketUnit(c, true)
			}
		}
		if err := writeDefinition(sockPath, []byte(text), c.Scope); err != nil {
			return err
		}
	}
	if err := m.daemonReload(ctx); err != nil {
		return err
	}
	if len(c.Listen) == 0 && oldSocket {
		// The reload above dropped the service's need for the socket,
		// so stopping the socket leaves the service running. Stop and
		// disable it while its file still exists, then remove it.
		if err := m.runJob(ctx, "StopUnit", sock); err != nil {
			return err
		}
		if err := m.disable(ctx, sock); err != nil {
			return err
		}
		if err := os.Remove(sockPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fileErr(err)
		}
		if err := m.daemonReload(ctx); err != nil {
			return err
		}
	}
	var enable, disable []string
	if c.Start == StartAuto {
		enable = append(enable, svc)
	} else {
		disable = append(disable, svc)
	}
	if len(c.Listen) > 0 {
		enable = append(enable, sock)
	}
	if len(disable) > 0 {
		if err := m.disable(ctx, disable...); err != nil {
			return err
		}
	}
	if len(enable) > 0 {
		if err := m.enable(ctx, enable...); err != nil {
			return err
		}
	}
	if len(c.Listen) > 0 {
		// The socket listens from now on; the service starts on the
		// first connection (or now, with Start). The restart opens the
		// addresses as written: daemon-reload closes a socket whose
		// address changed and leaves the unit "listening", so starting
		// it would do nothing. Restarting the socket of a running
		// service would restart the service too: then the old addresses
		// answer until the service restarts or stops, which takes the
		// socket along (PartOf, see socketUnit).
		svcProps, err := m.unitProps(ctx, svc, sdUnit)
		if err != nil {
			return err
		}
		if !isInactive(svcProps) {
			return nil
		}
		if err := m.runJob(ctx, "RestartUnit", sock); err != nil {
			return err
		}
	}
	return nil
}

func isInactive(props map[string]any) bool {
	s, _ := props["ActiveState"].(string)
	return s == "inactive" || s == "failed" || s == ""
}

func uninstall(ctx context.Context, scope Scope, name string) error {
	if err := supported(); err != nil {
		return err
	}
	dir, err := unitDir(scope)
	if err != nil {
		return err
	}
	svcPath := filepath.Join(dir, name+".service")
	sockPath := filepath.Join(dir, name+".socket")
	present, own, err := readOwnUnit(svcPath)
	if err != nil {
		return err
	}
	if present && !own {
		return fmt.Errorf("%w: %s", ErrExists, svcPath)
	}
	sockPresent, sockOwn, err := readOwnUnit(sockPath)
	if err != nil {
		return err
	}
	if sockPresent && !sockOwn {
		return fmt.Errorf("%w: %s", ErrExists, sockPath)
	}
	if !present && !sockPresent {
		return notOurs(ctx, scope, name, dir)
	}
	// From here each unit in units has its file, with our marker. Without
	// the service file only our socket is removed: nothing proves a
	// service still loaded under that name ours.
	// Polkit may let a user stop and disable the service without root,
	// but not remove its files: fail before changing anything.
	const wOK = 2
	if err := syscall.Access(dir, wOK); err != nil {
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EROFS) {
			err = fmt.Errorf("%w: %s: %w", fs.ErrPermission, dir, err)
		}
		return fileErr(err)
	}
	m, err := connectSystemd(ctx, scope, name)
	if err != nil {
		return err
	}
	defer m.close()
	var units []string
	if sockPresent {
		units = append(units, name+".socket") // socket first, so no connection restarts the service
	}
	if present {
		units = append(units, name+".service")
	}
	for _, u := range units {
		if err := m.runJob(ctx, "StopUnit", u); err != nil {
			// systemd cannot stop a unit whose file it refused to
			// load, and such a unit does not run.
			var ce *dbus.CallError
			props, perr := m.unitProps(ctx, u, sdUnit)
			if errors.As(err, &ce) && ce.Name == "org.freedesktop.systemd1.NoSuchUnit" && perr == nil && isInactive(props) {
				continue
			}
			return err
		}
	}
	if err := m.disable(ctx, units...); err != nil {
		return err
	}
	if !present {
		// Enable links to our removed service file are in folders this
		// package writes; systemd may refuse without the file. A service
		// of that name from another file is left enabled.
		props, err := m.unitProps(ctx, name+".service", sdUnit)
		if err != nil {
			return err
		}
		frag, _ := props["FragmentPath"].(string)
		if !unitLoaded(props) || inDir(frag, dir, name+".service") {
			m.disable(ctx, name+".service")
		}
	}
	for _, p := range []string{sockPath, svcPath} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fileErr(err)
		}
	}
	if err := m.daemonReload(ctx); err != nil {
		return err
	}
	for _, u := range units {
		m.call(ctx, "ResetFailedUnit", "s", u) // only clears a failed state
	}
	return nil
}

// notOurs is Uninstall's answer when neither of our unit files is in
// dir. Without a file there is no marker to prove a loaded unit (service
// or socket) ours, so nothing is stopped. A stopped unit loaded from our
// removed file (Uninstall stops before it removes files, so one whose
// final reload failed) is forgotten with a reload, as "systemctl
// daemon-reload" would, and the answer is ErrNotInstalled. A unit that
// still runs, or one loaded from somewhere else (a vendor unit, or one
// in another folder), gives ErrExists.
func notOurs(ctx context.Context, scope Scope, name, dir string) error {
	m, err := connectSystemd(ctx, scope, name)
	if err != nil {
		return err
	}
	defer m.close()
	leftover := false
	for _, u := range []string{name + ".service", name + ".socket"} {
		props, err := m.unitProps(ctx, u, sdUnit)
		if err != nil {
			return err
		}
		frag, _ := props["FragmentPath"].(string)
		switch {
		case !isInactive(props):
			return fmt.Errorf("%w: %s is running, from a unit file that is not this package's or no longer exists (%s)", ErrExists, u, frag)
		case !unitLoaded(props):
			continue
		case frag != "" && inDir(frag, dir, u):
			if _, err := os.Lstat(frag); errors.Is(err, fs.ErrNotExist) {
				leftover = true
				continue
			}
		}
		if frag != "" {
			return fmt.Errorf("%w: %s", ErrExists, frag)
		}
		return fmt.Errorf("%w: unit %s", ErrExists, u)
	}
	if leftover {
		if err := m.daemonReload(ctx); err != nil {
			return err
		}
	}
	return ErrNotInstalled
}

// inDir reports whether path names file in dir, allowing for links in
// dir's own path (systemd may report /var/home for /home).
func inDir(path, dir, file string) bool {
	if path == filepath.Join(dir, file) {
		return true
	}
	if filepath.Base(path) != file {
		return false
	}
	a, err1 := filepath.EvalSymlinks(filepath.Dir(path))
	b, err2 := filepath.EvalSymlinks(dir)
	return err1 == nil && err2 == nil && a == b
}

// unitLoaded reports whether systemd has a unit by that name.
func unitLoaded(props map[string]any) bool {
	s, _ := props["LoadState"].(string)
	return s != "not-found" && s != ""
}

func start(ctx context.Context, scope Scope, name string) error {
	return startStop(ctx, scope, name, true)
}

func stop(ctx context.Context, scope Scope, name string) error {
	return startStop(ctx, scope, name, false)
}

// startStop starts or stops <name>.service. A start also starts the
// socket, which the service requires. A stop stops the socket first, so
// a new connection does not start the service again.
func startStop(ctx context.Context, scope Scope, name string, up bool) error {
	if err := supported(); err != nil {
		return err
	}
	m, err := connectSystemd(ctx, scope, name)
	if err != nil {
		return err
	}
	defer m.close()
	props, err := m.unitProps(ctx, name+".service", sdUnit)
	if err != nil {
		return err
	}
	if !unitLoaded(props) && (up || isInactive(props)) {
		return ErrNotInstalled // a unit that runs without its file can still be stopped
	}
	sockProps, err := m.unitProps(ctx, name+".socket", sdUnit)
	if err != nil {
		return err
	}
	if up {
		// A reinstall while the service ran may have left the socket
		// "listening" on nothing, when the program then ended by itself:
		// PartOf marks such a socket.
		partOf, _ := sockProps["PartOf"].([]string)
		if slices.Contains(partOf, name+".service") && !isInactive(sockProps) && isInactive(props) {
			if err := m.runJob(ctx, "RestartUnit", name+".socket"); err != nil {
				return err
			}
		}
		return m.runJob(ctx, "StartUnit", name+".service")
	}
	if unitLoaded(sockProps) {
		if err := m.runJob(ctx, "StopUnit", name+".socket"); err != nil {
			return err
		}
	}
	return m.runJob(ctx, "StopUnit", name+".service")
}

func reload(ctx context.Context, scope Scope, name string) error {
	if err := supported(); err != nil {
		return err
	}
	m, err := connectSystemd(ctx, scope, name)
	if err != nil {
		return err
	}
	defer m.close()
	for {
		props, err := m.unitProps(ctx, name+".service", sdUnit)
		if err != nil {
			return err
		}
		if !unitLoaded(props) && isInactive(props) {
			return ErrNotInstalled
		}
		active, _ := props["ActiveState"].(string)
		sub, _ := props["SubState"].(string)
		switch {
		case active == "active", active == "reloading", active == "refreshing":
			if can, _ := props["CanReload"].(bool); !can {
				return ErrNoReload
			}
			return m.runJob(ctx, "ReloadUnit", name+".service")
		case active == "activating" && !strings.HasPrefix(sub, "auto-restart"):
			svc, err := m.unitProps(ctx, name+".service", sdService)
			if err != nil {
				return err
			}
			if typ, _ := svc["Type"].(string); typ == "exec" || typ == "simple" {
				// The program has not been run yet, and once it has,
				// nothing says when it is ready for a signal.
				return ErrNotRunning
			}
			// It may have read its settings already: wait until it is
			// ready.
			if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
				return err
			}
		default:
			return ErrNotRunning // systemd would only say "job invalid"
		}
	}
}

func query(ctx context.Context, scope Scope, name string) (Info, error) {
	if err := supported(); err != nil {
		return Info{}, err
	}
	m, err := connectSystemd(ctx, scope, name)
	if err != nil {
		return Info{}, err
	}
	defer m.close()
	unit, err := m.unitProps(ctx, name+".service", sdUnit)
	if err != nil {
		return Info{}, err
	}
	if s, _ := unit["LoadState"].(string); s == "not-found" {
		return Info{State: NotInstalled}, nil
	}
	svc, err := m.unitProps(ctx, name+".service", sdService)
	if err != nil {
		return Info{}, err
	}
	return infoFrom(unit, svc), nil
}

// infoFrom maps systemd unit and service properties to Info.
func infoFrom(unit, svc map[string]any) Info {
	var in Info
	active, _ := unit["ActiveState"].(string)
	switch active {
	case "active", "reloading", "refreshing":
		in.State = Running
	case "activating":
		in.State = Starting
	case "deactivating":
		in.State = Stopping
	case "failed":
		in.State = Failed
	default:
		in.State = Stopped
	}
	fileState, _ := unit["UnitFileState"].(string)
	in.AutoStart = fileState == "enabled" || fileState == "enabled-runtime"
	if pid, ok := svc["MainPID"].(uint32); ok && pid != 0 && (in.State == Running || in.State == Starting || in.State == Stopping) {
		in.PID = int(pid)
	}
	// ExecMainCode is a waitid si_code: 1 (CLD_EXITED) means the process
	// exited and ExecMainStatus is its exit status.
	if code, ok := svc["ExecMainCode"].(int32); ok && code == 1 {
		if st, ok := svc["ExecMainStatus"].(int32); ok {
			in.ExitCode, in.ExitKnown = int(st), true
		}
	}
	return in
}

// systemd is a connection to one service manager.
type systemd struct {
	c    *dbus.Client
	dest string // the manager's unique bus name
	name string // the service name; only its units' jobs are kept

	mu   sync.Mutex
	jobs map[string]string // job path -> result, from JobRemoved
	wake chan struct{}
}

// connectSystemd connects to the system manager (System) or the user's
// manager (User), and asks it for job signals.
func connectSystemd(ctx context.Context, scope Scope, name string) (*systemd, error) {
	var c *dbus.Client
	var err error
	if scope == System {
		c, err = dbus.SystemClientContext(ctx)
	} else {
		c, err = userBus(ctx)
	}
	if err != nil {
		switch {
		case errors.Is(err, ErrUnsupported):
			return nil, err
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case noBus(err):
			return nil, fmt.Errorf("%w (no %s bus: %w)", ErrUnsupported, scope, err)
		}
		// Anything else (no rights, a timeout, a bus restarting) is not
		// a sign that systemd is missing.
		return nil, fmt.Errorf("service: cannot reach the %s service manager: %w", scope, err)
	}
	m := &systemd{c: c, name: name, jobs: map[string]string{}, wake: make(chan struct{}, 1)}
	vs, err := c.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "GetNameOwner", "s", sdName)
	if err != nil || len(vs) != 1 {
		c.Close()
		var ce *dbus.CallError
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.As(err, &ce) && ce.Name == "org.freedesktop.DBus.Error.NameHasNoOwner":
			return nil, fmt.Errorf("%w (no %s service manager on the bus)", ErrUnsupported, scope)
		}
		if err == nil {
			err = errors.New("unexpected reply")
		}
		return nil, fmt.Errorf("service: finding the %s service manager: %w", scope, err)
	}
	m.dest, _ = vs[0].(string)
	if _, err := c.Subscribe(ctx, dbus.Match{Sender: sdName, Path: sdPath, Iface: sdManager, Member: "JobRemoved"}, m.jobRemoved); err != nil {
		c.Close()
		return nil, err
	}
	// Subscribe tells the manager to send signals to this client; on the
	// system bus a normal user may call it.
	if _, err := m.call(ctx, "Subscribe", ""); err != nil {
		c.Close()
		return nil, err
	}
	return m, nil
}

// userBus connects to the session bus, or without an address to
// $XDG_RUNTIME_DIR/bus, where the user manager listens.
func userBus(ctx context.Context) (*dbus.Client, error) {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return dbus.SessionClientContext(ctx)
	}
	rt := os.Getenv("XDG_RUNTIME_DIR")
	if !strings.HasPrefix(rt, "/") {
		return nil, fmt.Errorf("%w (no user session bus: DBUS_SESSION_BUS_ADDRESS and XDG_RUNTIME_DIR are not set)", ErrUnsupported)
	}
	conn, err := dbus.DialContext(ctx, "unix", filepath.Join(rt, "bus"))
	if err != nil {
		return nil, err
	}
	return dbus.NewClient(conn), nil
}

// noBus reports a connect error that means no bus listens there.
func noBus(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)
}

func (m *systemd) close() { m.c.Close() }

func (m *systemd) jobRemoved(msg *dbus.Message) {
	vs, err := msg.Values()
	if err != nil || len(vs) != 4 {
		return
	}
	job, _ := vs[1].(string)
	unit, _ := vs[2].(string)
	result, _ := vs[3].(string)
	if unit != m.name+".service" && unit != m.name+".socket" {
		return // the manager reports every job; keep only ours
	}
	m.mu.Lock()
	m.jobs[job] = result
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// call calls a Manager method on the manager's unique name and maps
// access errors to ErrNeedsElevation.
func (m *systemd) call(ctx context.Context, method, sig string, args ...any) ([]any, error) {
	vs, err := m.c.Call(ctx, m.dest, sdPath, sdManager, method, sig, args...)
	return vs, callErr(method, err)
}

// callErr maps D-Bus errors: access denied, or a polkit check that would
// need an interactive prompt (never asked for), is ErrNeedsElevation.
func callErr(method string, err error) error {
	if err == nil {
		return nil
	}
	var ce *dbus.CallError
	if errors.As(err, &ce) {
		switch ce.Name {
		case "org.freedesktop.DBus.Error.AccessDenied",
			"org.freedesktop.DBus.Error.InteractiveAuthorizationRequired",
			"org.freedesktop.systemd1.AccessDenied":
			return fmt.Errorf("%w (systemd %s: %s)", ErrNeedsElevation, method, ce.Message)
		}
	}
	return fmt.Errorf("service: systemd %s: %w", method, err)
}

// daemonReload makes the manager read its unit files again.
func (m *systemd) daemonReload(ctx context.Context) error {
	_, err := m.call(ctx, "Reload", "")
	return err
}

// version returns the manager's version number.
func (m *systemd) version(ctx context.Context) (int, error) {
	v, err := m.c.GetProperty(ctx, m.dest, sdPath, sdManager, "Version")
	if err != nil {
		return 0, callErr("Version", err)
	}
	s, _ := v.(string)
	return systemdVersion(s), nil
}

func (m *systemd) enable(ctx context.Context, units ...string) error {
	_, err := m.call(ctx, "EnableUnitFiles", "asbb", units, false, true)
	return err
}

func (m *systemd) disable(ctx context.Context, units ...string) error {
	_, err := m.call(ctx, "DisableUnitFiles", "asb", units, false)
	return err
}

// runJob calls StartUnit, StopUnit, RestartUnit or ReloadUnit with mode "replace" and
// waits for the job to finish.
func (m *systemd) runJob(ctx context.Context, method, unit string) error {
	vs, err := m.call(ctx, method, "ss", unit, "replace")
	if err != nil {
		return err
	}
	if len(vs) != 1 {
		return fmt.Errorf("service: systemd %s: unexpected reply", method)
	}
	job, _ := vs[0].(string)
	for {
		m.mu.Lock()
		result, done := m.jobs[job]
		delete(m.jobs, job)
		m.mu.Unlock()
		if done {
			if result == "done" {
				return nil
			}
			return fmt.Errorf("service: systemd %s %s: job %s", method, unit, result)
		}
		select {
		case <-m.wake:
		case <-m.c.Done():
			return fmt.Errorf("service: systemd %s %s: connection closed", method, unit)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// unitProps loads unit (without starting it) and returns the properties
// of iface.
func (m *systemd) unitProps(ctx context.Context, unit, iface string) (map[string]any, error) {
	vs, err := m.call(ctx, "LoadUnit", "s", unit)
	if err != nil {
		return nil, err
	}
	if len(vs) != 1 {
		return nil, errors.New("service: systemd LoadUnit: unexpected reply")
	}
	path, _ := vs[0].(string)
	props, err := m.c.GetAllProperties(ctx, m.dest, path, iface)
	if err != nil {
		return nil, callErr("GetAll", err)
	}
	return props, nil
}
