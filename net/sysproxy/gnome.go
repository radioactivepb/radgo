package sysproxy

import (
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// gnomeDesktops are the XDG_CURRENT_DESKTOP names whose proxy settings
// are GNOME's org.gnome.system.proxy keys.
var gnomeDesktops = []string{"GNOME", "GNOME-Classic", "GNOME-Flashback", "Unity", "X-Cinnamon", "Cinnamon", "Budgie", "Pantheon"}

// isGNOME reports whether XDG_CURRENT_DESKTOP names a desktop that keeps
// its proxy settings in GNOME's keys.
func isGNOME(getenv func(string) string) bool {
	for _, s := range strings.Split(getenv("XDG_CURRENT_DESKTOP"), ":") {
		for _, g := range gnomeDesktops {
			if strings.EqualFold(strings.TrimSpace(s), g) {
				return true
			}
		}
	}
	return false
}

// gnomeSettings are GNOME's proxy settings (org.gnome.system.proxy).
type gnomeSettings struct {
	mode               string // "none", "manual" or "auto"
	pac                string // autoconfig-url
	ignore             bypass
	http, https, socks *url.URL // nil when not configured
}

func (g *gnomeSettings) manual() bool { return g.mode == "manual" }
func (g *gnomeSettings) auto() bool   { return g.mode == "auto" }

// proxy picks the proxy for u from manual settings, as the schema says:
// the http proxy for http, the https proxy for https (else the http
// proxy), and the SOCKS proxy for anything those leave out, other
// schemes included. The result is the caller's own copy.
func (g *gnomeSettings) proxy(u *url.URL) *url.URL {
	if g.ignore.match(u) {
		return nil
	}
	var p *url.URL
	switch u.Scheme {
	case "http", "ws":
		p = g.http
	case "https", "wss":
		p = g.https
		if p == nil {
			p = g.http
		}
	}
	if p == nil {
		p = g.socks
	}
	if p == nil {
		return nil
	}
	// A copy, so a caller changing the URL does not change the cached
	// settings. url.Userinfo is immutable, so sharing it is safe.
	c := *p
	return &c
}

// dconfDB is one database of the dconf profile.
type dconfDB struct {
	path string
	mod  time.Time
	size int64
	tbl  gvdbTable // empty when missing or unreadable
	lock gvdbTable // a system database's ".locks"
}

// dconfReader reads GNOME's proxy settings from the dconf databases
// named by the user's dconf profile, reading a database again when its
// time stamp or size changes (dconf replaces the file on every write).
type dconfReader struct {
	mu  sync.Mutex
	dbs []*dconfDB
	g   gnomeSettings
	ok  bool // g is current for the files as last seen
}

// maxDconfProfile bounds the profile read and the databases it names.
const (
	maxDconfProfile = 64 << 10
	maxDconfDBs     = 16
)

// newDconf opens the dconf profile, as dconf finds it: $DCONF_PROFILE
// (a path, or a name looked up as below); else /run/dconf/user/<uid>,
// $XDG_RUNTIME_DIR/dconf.profile, then the profile named "user" in
// /etc/dconf/profile and $XDG_DATA_DIRS/dconf/profile; else just the
// user's own database "user". root prefixes the system paths (tests).
func newDconf(root string, getenv func(string) string, uid int) *dconfReader {
	var tries []string
	named := func(name string) {
		if strings.ContainsRune(name, '/') {
			return
		}
		tries = append(tries, filepath.Join(root, "/etc/dconf/profile", name))
		dirs := getenv("XDG_DATA_DIRS")
		if dirs == "" {
			dirs = "/usr/local/share:/usr/share"
		}
		for _, d := range strings.Split(dirs, ":") {
			if filepath.IsAbs(d) {
				tries = append(tries, filepath.Join(root, d, "dconf/profile", name))
			}
		}
	}
	if p := getenv("DCONF_PROFILE"); p != "" {
		if filepath.IsAbs(p) {
			tries = append(tries, filepath.Join(root, p))
		} else {
			named(p)
		}
	} else {
		if uid >= 0 {
			tries = append(tries, filepath.Join(root, "/run/dconf/user", strconv.Itoa(uid)))
		}
		if rt := getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(rt) {
			tries = append(tries, filepath.Join(root, rt, "dconf.profile"))
		}
		named("user")
	}
	profile := "user-db:user"
	for _, p := range tries {
		if data, err := readSmall(p, maxDconfProfile); err == nil {
			profile = string(data)
			break
		}
	}
	r := &dconfReader{}
	for _, line := range strings.Split(profile, "\n") {
		line = strings.TrimSpace(line)
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		kind, name, ok := strings.Cut(line, ":")
		if !ok || name == "" || len(r.dbs) == maxDconfDBs {
			continue
		}
		var path string
		switch kind {
		case "user-db":
			cfg := getenv("XDG_CONFIG_HOME")
			if !filepath.IsAbs(cfg) {
				home := getenv("HOME")
				if home == "" {
					continue
				}
				cfg = filepath.Join(home, ".config")
			}
			path = filepath.Join(cfg, "dconf", name)
		case "system-db":
			path = filepath.Join(root, "/etc/dconf/db", name)
		case "file-db":
			path = filepath.Join(root, name)
		default: // service-db: kept by the dconf service, not a file
			continue
		}
		if !strings.ContainsRune(name, '/') || kind == "file-db" {
			r.dbs = append(r.dbs, &dconfDB{path: path})
		}
	}
	return r
}

// readSmall reads a file of at most max bytes.
func readSmall(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, max))
}

// settings returns GNOME's proxy settings, read again when a database
// changed.
func (r *dconfReader) settings() gnomeSettings {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, db := range r.dbs {
		fi, err := os.Stat(db.path)
		if err != nil {
			if db.tbl.data != nil || !db.mod.IsZero() {
				*db, r.ok = dconfDB{path: db.path}, false
			}
			continue
		}
		if fi.ModTime().Equal(db.mod) && fi.Size() == db.size {
			continue
		}
		*db, r.ok = dconfDB{path: db.path, mod: fi.ModTime(), size: fi.Size()}, false
		if fi.Size() > maxDconfFile {
			continue
		}
		data, err := readSmall(db.path, maxDconfFile)
		if err != nil {
			continue
		}
		if t, ok := gvdbOpen(data); ok {
			db.tbl = t
			db.lock, _ = t.table(".locks")
		}
	}
	if !r.ok {
		r.g, r.ok = r.read(), true
	}
	return r.g
}

// lookup returns the value of a dconf key as dconf does: from the first
// database that has it, but no earlier than the last database that
// locks it.
func (r *dconfReader) lookup(key string) (typ string, b []byte, ok bool) {
	from := 0
	for i := len(r.dbs) - 1; i > 0; i-- {
		if r.dbs[i].lock.has(key) {
			from = i
			break
		}
	}
	for _, db := range r.dbs[from:] {
		if typ, b, ok := db.tbl.value(key); ok {
			return typ, b, true
		}
	}
	return "", nil, false
}

func (r *dconfReader) str(key, def string) string {
	if typ, b, ok := r.lookup(key); ok && typ == "s" {
		if s, ok := gvString(b); ok {
			return s
		}
	}
	return def
}

func (r *dconfReader) num(key string, def int32) int32 {
	if typ, b, ok := r.lookup(key); ok && typ == "i" {
		if n, ok := gvInt32(b); ok {
			return n
		}
	}
	return def
}

func (r *dconfReader) flag(key string, def bool) bool {
	if typ, b, ok := r.lookup(key); ok && typ == "b" {
		if v, ok := gvBool(b); ok {
			return v
		}
	}
	return def
}

func (r *dconfReader) strs(key string, def []string) []string {
	if typ, b, ok := r.lookup(key); ok && typ == "as" {
		if v, ok := gvStrings(b); ok {
			return v
		}
	}
	return def
}

// read reads the org.gnome.system.proxy keys, with the schema's defaults
// for keys no database sets.
func (r *dconfReader) read() gnomeSettings {
	const dir = "/system/proxy/"
	g := gnomeSettings{mode: r.str(dir+"mode", "none"), pac: r.str(dir+"autoconfig-url", "")}
	if !g.manual() {
		return g
	}
	// GLib's ignore-hosts: "example.com", ".example.com" and
	// "*.example.com" all mean the domain and its subdomains.
	for _, h := range r.strs(dir+"ignore-hosts", []string{"localhost", "127.0.0.0/8", "::1"}) {
		h = strings.ToLower(strings.TrimSpace(h))
		if rest, ok := strings.CutPrefix(h, "*."); ok && !strings.Contains(rest, "*") {
			h = rest
		} else if rest, ok := strings.CutPrefix(h, "."); ok {
			h = rest
		}
		if h != "" {
			g.ignore = append(g.ignore, h)
		}
	}
	g.http = gnomeProxy(r.str(dir+"http/host", ""), r.num(dir+"http/port", 8080), "http")
	if g.http != nil && r.flag(dir+"http/use-authentication", false) {
		if user := r.str(dir+"http/authentication-user", ""); user != "" {
			g.http.User = url.UserPassword(user, r.str(dir+"http/authentication-password", ""))
		}
	}
	g.https = gnomeProxy(r.str(dir+"https/host", ""), r.num(dir+"https/port", 0), "http")
	g.socks = gnomeProxy(r.str(dir+"socks/host", ""), r.num(dir+"socks/port", 0), "socks5")
	return g
}

// gnomeProxy is the proxy at host and port, or nil when the host is
// empty or the port is not 1-65535 (the schema's "not configured").
func gnomeProxy(host string, port int32, scheme string) *url.URL {
	host = strings.TrimSpace(host)
	if _, rest, ok := strings.Cut(host, "://"); ok {
		host = strings.TrimSuffix(rest, "/")
	}
	if host == "" || port <= 0 || port > 65535 {
		return nil
	}
	return proxyURL(net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(int(port))), scheme)
}
