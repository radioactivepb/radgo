package x11

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
)

// Xauthority address families.
const (
	FamilyInternet  = 0
	FamilyInternet6 = 6
	FamilyLocal     = 256
	FamilyWild      = 65535
)

// AuthEntry is one record of an Xauthority file.
type AuthEntry struct {
	Family  uint16
	Address []byte
	Number  string // display number, "" for any
	Name    string // e.g. "MIT-MAGIC-COOKIE-1"
	Data    []byte
}

// ParseXauthority reads every record of an Xauthority file (big-endian
// length-prefixed fields, as libXau writes them).
func ParseXauthority(b []byte) ([]AuthEntry, error) {
	var out []AuthEntry
	r := bytes.NewReader(b)
	field := func() ([]byte, error) {
		var n uint16
		if err := binary.Read(r, binary.BigEndian, &n); err != nil {
			return nil, err
		}
		f := make([]byte, n)
		if _, err := io.ReadFull(r, f); err != nil {
			return nil, err
		}
		return f, nil
	}
	for r.Len() > 0 {
		var e AuthEntry
		if err := binary.Read(r, binary.BigEndian, &e.Family); err != nil {
			return out, err
		}
		var fs [4][]byte
		for i := range fs {
			f, err := field()
			if err != nil {
				return out, errors.New("x11: truncated Xauthority record")
			}
			fs[i] = f
		}
		e.Address, e.Number, e.Name, e.Data = fs[0], string(fs[1]), string(fs[2]), fs[3]
		out = append(out, e)
	}
	return out, nil
}

// XauthorityPath returns $XAUTHORITY, or ~/.Xauthority.
func XauthorityPath() string {
	if p := os.Getenv("XAUTHORITY"); p != "" {
		return p
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".Xauthority")
	}
	return ""
}

// FindAuth picks the MIT-MAGIC-COOKIE-1 entry for a display, as
// XauGetBestAuthByAddr does: the family and address must match (or the
// entry is FamilyWild), and the display number must match or be empty.
// family and addr describe the connection: FamilyLocal and the host name
// for a unix socket or a loopback TCP connection, FamilyInternet(6) and
// the IP otherwise.
func FindAuth(entries []AuthEntry, family uint16, addr []byte, number int) (name string, data []byte, ok bool) {
	num := strconv.Itoa(number)
	for _, e := range entries {
		if e.Name != "MIT-MAGIC-COOKIE-1" {
			continue
		}
		if e.Family != FamilyWild && (e.Family != family || !bytes.Equal(e.Address, addr)) {
			continue
		}
		if e.Number != "" && e.Number != num {
			continue
		}
		return e.Name, e.Data, true
	}
	return "", nil, false
}

// authFor works out the connection's family and address and finds its
// cookie in the user's Xauthority file. No file or no entry means no
// authorization, which servers using host-based access accept.
func authFor(d Display, c net.Conn) (string, []byte) {
	path := XauthorityPath()
	if path == "" {
		return "", nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", nil
	}
	entries, _ := ParseXauthority(b)
	family, addr := uint16(FamilyLocal), []byte(nil)
	if h, err := os.Hostname(); err == nil {
		addr = []byte(h)
	}
	if ta, ok := c.RemoteAddr().(*net.TCPAddr); ok && !ta.IP.IsLoopback() {
		if ip4 := ta.IP.To4(); ip4 != nil {
			family, addr = FamilyInternet, ip4
		} else {
			family, addr = FamilyInternet6, ta.IP.To16()
		}
	}
	name, data, _ := FindAuth(entries, family, addr, d.Number)
	return name, data
}
