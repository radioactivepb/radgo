package ibus

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// D-Bus names of the IBus protocol, from ibus src/ibusshare.h and
// portal/portal.c. Fcitx5's IBus frontend uses the same names.
const (
	ibusName      = "org.freedesktop.IBus" // private bus destination and interface
	ibusPath      = "/org/freedesktop/IBus"
	portalName    = "org.freedesktop.portal.IBus" // destination on the session bus
	portalIface   = "org.freedesktop.IBus.Portal"
	contextIface  = "org.freedesktop.IBus.InputContext"
	busName       = "org.freedesktop.DBus"
	busPath       = "/org/freedesktop/DBus"
	maxAddrFile   = 16 << 10 // bytes read from an address file
	maxEnvAddress = 4 << 10  // longest IBUS_ADDRESS taken
)

// Target is one place a daemon may answer.
type Target struct {
	// Addr is a D-Bus address (unix:path=... or unix:abstract=...).
	// Empty with Portal means the session bus.
	Addr string
	// Portal: call org.freedesktop.portal.IBus on the session bus
	// instead of org.freedesktop.IBus on Addr.
	Portal bool
	// From says where Addr came from, for logs: "IBUS_ADDRESS", the
	// address file's path, or "portal".
	From string
}

// env is what discovery reads, replaceable in tests.
type env struct {
	getenv   func(string) string
	readFile func(string) ([]byte, error) // reads at most maxAddrFile bytes
	exists   func(string) bool
}

var realEnv = env{
	getenv:   os.Getenv,
	readFile: readLimited,
	exists: func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	},
}

// readLimited reads at most maxAddrFile bytes of a regular file. It
// opens with O_NONBLOCK and refuses anything else, so an
// IBUS_ADDRESS_FILE that names a FIFO or a device cannot block the
// connecting goroutine for ever (#47 comment 6532 N3).
func readLimited(p string) ([]byte, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, errNotRegular
	}
	return io.ReadAll(io.LimitReader(f, maxAddrFile))
}

var errNotRegular = errors.New("ibus: not a regular file")

// Targets lists where to look for a daemon, in order: IBUS_ADDRESS, or
// else the address file (see AddressFile); then the portal name on the
// session bus. The address comes first because GTK and Qt use the
// portal only inside a sandbox, and because on a machine with IBus
// installed but not running, a call to the portal name starts
// ibus-portal by D-Bus activation for nothing (Connect asks the bus
// whether the name has an owner first, outside a sandbox).
func Targets() []Target { return targets(realEnv) }

func targets(e env) []Target {
	var ts []Target
	if a := e.getenv("IBUS_ADDRESS"); a != "" && len(a) <= maxEnvAddress {
		ts = append(ts, Target{Addr: a, From: "IBUS_ADDRESS"})
	} else if p := addressFile(e); p != "" {
		if b, err := e.readFile(p); err == nil {
			if a := parseAddressFile(b); a != "" {
				ts = append(ts, Target{Addr: a, From: p})
			}
		}
	}
	return append(ts, Target{Portal: true, From: "portal"})
}

// AddressFile returns the path of the file in which ibus-daemon (or
// Fcitx5) writes its bus address for this display, as libibus's
// ibus_get_socket_path names it, or "" when it cannot be named.
//
// IBUS_ADDRESS_FILE wins. Otherwise the name is
// $XDG_CONFIG_HOME/ibus/bus/<machine-id>-<host>-<display>, where with
// WAYLAND_DISPLAY set host is "unix" and display is WAYLAND_DISPLAY,
// and otherwise both come from DISPLAY ("host:display.screen", the
// screen cut off, host "unix" when empty). The machine id is the first
// of /var/lib/dbus/machine-id and /etc/machine-id that can be read, else
// the literal "machine-id", as in libibus.
func AddressFile() string { return addressFile(realEnv) }

func addressFile(e env) string {
	if p := e.getenv("IBUS_ADDRESS_FILE"); p != "" {
		return p
	}
	cfg := e.getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		home := e.getenv("HOME")
		if home == "" {
			return ""
		}
		cfg = filepath.Join(home, ".config")
	}
	id := machineID(e)
	host, num := "unix", "0"
	// libibus takes a WAYLAND_DISPLAY that is set but empty as the
	// Wayland form (a name ending in "-unix-"); here it counts as unset,
	// which is what a test run with WAYLAND_DISPLAY= under Xvfb wants.
	// No daemon writes the "-unix-" name, so nothing is lost (#47
	// comment 6532 N5).
	if w := e.getenv("WAYLAND_DISPLAY"); w != "" {
		num = w
	} else if d := e.getenv("DISPLAY"); d != "" {
		h, rest, ok := strings.Cut(d, ":")
		if ok {
			num, _, _ = strings.Cut(rest, ".")
		} else {
			num = "0"
		}
		if h != "" {
			host = h
		}
	}
	name := id + "-" + host + "-" + num
	if strings.ContainsAny(name, "/\x00") || len(name) > 255 {
		// A DISPLAY that is a socket path, or junk: libibus would build
		// a path no daemon writes.
		return ""
	}
	return filepath.Join(cfg, "ibus", "bus", name)
}

// machineID is libibus's ibus_get_local_machine_id: the first of
// /var/lib/dbus/machine-id and /etc/machine-id that can be read, or the
// literal "machine-id" when neither can, which is the name the daemon
// then writes too (#47 comment 6532 N2).
func machineID(e env) string {
	for _, p := range []string{"/var/lib/dbus/machine-id", "/etc/machine-id"} {
		b, err := e.readFile(p)
		if err != nil {
			continue
		}
		if id := strings.TrimSpace(string(b)); id != "" && len(id) <= 64 {
			return id
		}
	}
	return "machine-id"
}

// parseAddressFile returns the IBUS_ADDRESS value of an address file.
// The file holds "#" comments and KEY=value lines (IBUS_ADDRESS,
// IBUS_DAEMON_PID). The pid is not checked: a dead daemon's socket
// refuses the connection, and Connect moves on to the next target.
func parseAddressFile(b []byte) string {
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "IBUS_ADDRESS="); ok {
			if len(v) > maxEnvAddress {
				return ""
			}
			return v
		}
	}
	return ""
}

// errNoPortal is returned for the portal target outside a sandbox when
// nobody owns the portal name.
var errNoPortal = errors.New("ibus: no owner for " + portalName)

// inSandbox reports whether the process runs in a Flatpak sandbox, where
// the portal is the only way to the daemon and is started by activation.
func inSandbox(e env) bool { return e.exists("/.flatpak-info") }
