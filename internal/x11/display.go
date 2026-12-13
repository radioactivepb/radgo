package x11

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Display is a parsed DISPLAY value: [protocol/][host]:number[.screen].
type Display struct {
	Protocol string // "", "unix", "tcp" or "inet"/"inet6"
	Host     string // "" for the local unix socket
	Number   int
	Screen   int
	Path     string // a unix socket path given directly (DISPLAY=/path/to/socket[:N])
}

// ParseDisplay parses a DISPLAY value.
func ParseDisplay(s string) (Display, error) {
	var d Display
	if s == "" {
		return d, errors.New("x11: DISPLAY is not set")
	}
	if strings.HasPrefix(s, "/") {
		// A socket path, as XQuartz sets it: "/path/socket:0" or "/path".
		d.Protocol, d.Path = "unix", s
		if i := strings.LastIndexByte(s, ':'); i > 0 {
			if n, err := strconv.Atoi(strings.SplitN(s[i+1:], ".", 2)[0]); err == nil {
				d.Number = n
			}
		}
		return d, nil
	}
	rest := s
	if i := strings.IndexByte(rest, '/'); i >= 0 && i < strings.LastIndexByte(rest, ':') {
		d.Protocol, rest = rest[:i], rest[i+1:]
	}
	i := strings.LastIndexByte(rest, ':')
	if i < 0 {
		return d, fmt.Errorf("x11: bad DISPLAY %q", s)
	}
	host, num := rest[:i], rest[i+1:]
	if strings.HasSuffix(host, ":") { // DECnet "host::0" is not supported
		return d, fmt.Errorf("x11: DECnet DISPLAY %q is not supported", s)
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	scr := ""
	if j := strings.IndexByte(num, '.'); j >= 0 {
		num, scr = num[:j], num[j+1:]
	}
	n, err := strconv.Atoi(num)
	if err != nil || n < 0 {
		return d, fmt.Errorf("x11: bad display number in %q", s)
	}
	d.Number = n
	if scr != "" {
		if d.Screen, err = strconv.Atoi(scr); err != nil || d.Screen < 0 {
			return d, fmt.Errorf("x11: bad screen number in %q", s)
		}
	}
	if host == "unix" {
		host, d.Protocol = "", "unix"
	}
	d.Host = host
	if d.Protocol == "unix" && host != "" {
		return d, fmt.Errorf("x11: unix display %q names a host", s)
	}
	return d, nil
}

// Local reports whether the display is on this machine, so a unix socket
// (and with it MIT-SHM) can be used.
func (d Display) Local() bool {
	return d.Host == "" && d.Protocol != "tcp" && d.Protocol != "inet" && d.Protocol != "inet6"
}

// socketDir is where local X servers put their sockets. Tests change it.
var socketDir = "/tmp/.X11-unix"

// SocketPaths returns the unix socket addresses to try, in order: the
// file system socket, then the Linux abstract one. DialDisplay uses the
// abstract one only when its peer is this user or root (see DialDisplay).
func (d Display) SocketPaths() []string {
	if d.Path != "" {
		return []string{d.Path}
	}
	p := fmt.Sprintf("%s/X%d", socketDir, d.Number)
	return []string{p, "@" + p}
}

// TCPAddr returns host:port for a TCP connection (port 6000+N).
func (d Display) TCPAddr() string {
	h := d.Host
	if h == "" {
		h = "localhost"
	}
	if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	return h + ":" + strconv.Itoa(6000+d.Number)
}
