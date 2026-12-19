//go:build linux

package wltest

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Compositor names the compositor the tests talk to: the process on the
// other end of the socket in $WAYLAND_DISPLAY (resolved as
// wayland.Dial resolves it). It returns the process id and its command
// name ("sway", "weston"). The socket's name says nothing: sway and
// Weston both pick the first free wayland-N, and under
// testutil.IsolatedMain WAYLAND_DISPLAY is an absolute path (#288).
func Compositor() (pid int, name string, err error) {
	if os.Getenv("WAYLAND_SOCKET") != "" {
		return 0, "", errors.New("wltest: WAYLAND_SOCKET is set; no socket path to ask")
	}
	path := os.Getenv("WAYLAND_DISPLAY")
	if path == "" {
		path = "wayland-0"
	}
	if !filepath.IsAbs(path) {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			return 0, "", errors.New("wltest: XDG_RUNTIME_DIR is not set")
		}
		path = filepath.Join(dir, path)
	}
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return 0, "", fmt.Errorf("wltest: %w", err)
	}
	defer c.Close()
	rc, err := c.SyscallConn()
	if err != nil {
		return 0, "", err
	}
	var cred *syscall.Ucred
	var serr error
	if err := rc.Control(func(fd uintptr) {
		cred, serr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, "", err
	}
	if serr != nil {
		return 0, "", fmt.Errorf("wltest: SO_PEERCRED: %w", serr)
	}
	comm, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", cred.Pid))
	if err != nil {
		return int(cred.Pid), "", fmt.Errorf("wltest: %w", err)
	}
	return int(cred.Pid), strings.TrimSpace(string(comm)), nil
}

// IsSway reports whether the compositor in $WAYLAND_DISPLAY is sway.
func IsSway() bool {
	_, name, err := Compositor()
	return err == nil && name == "sway"
}

// SwaySocket returns the IPC socket of the sway in $WAYLAND_DISPLAY:
// $SWAYSOCK when set, otherwise sway-ipc.<uid>.<pid>.sock next to the
// Wayland socket.
func SwaySocket() (string, error) {
	if s := os.Getenv("SWAYSOCK"); s != "" {
		return s, nil
	}
	pid, name, err := Compositor()
	if err != nil {
		return "", err
	}
	if name != "sway" {
		return "", fmt.Errorf("wltest: the compositor is %q, not sway", name)
	}
	path := os.Getenv("WAYLAND_DISPLAY")
	if path == "" {
		path = "wayland-0"
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), path)
	}
	sock := filepath.Join(filepath.Dir(path), fmt.Sprintf("sway-ipc.%d.%d.sock", os.Getuid(), pid))
	if _, err := os.Stat(sock); err != nil {
		return "", fmt.Errorf("wltest: no sway IPC socket: %w", err)
	}
	return sock, nil
}
