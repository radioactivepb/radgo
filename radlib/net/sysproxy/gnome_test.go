package sysproxy

import (
	"encoding/binary"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// testdata/dconf-user is a real dconf database, written by dconf-service
// (GLib 2.80) for:
//
//	gsettings set org.gnome.system.proxy mode manual
//	gsettings set org.gnome.system.proxy ignore-hosts "['localhost', '*.corp.example', '10.0.0.0/8', '::1']"
//	gsettings set org.gnome.system.proxy.http host proxy.example
//	gsettings set org.gnome.system.proxy.http port 3128
//	gsettings set org.gnome.system.proxy.http use-authentication true
//	gsettings set org.gnome.system.proxy.http authentication-user ann
//	gsettings set org.gnome.system.proxy.http authentication-password p@ss
//	gsettings set org.gnome.system.proxy.socks host socks.example
//	gsettings set org.gnome.system.proxy.socks port 1080
//	gsettings set org.gnome.system.proxy autoconfig-url http://wpad.example/proxy.pac
//	gsettings set org.gnome.desktop.interface clock-format 12h

// gnomeS, gnomeI, gnomeB and gnomeAS serialize GVariants as dconf
// stores them: the value, a NUL and the type string.
func gnomeS(s string) []byte { return []byte(s + "\x00\x00s") }
func gnomeI(n int32) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(n)), 0, 'i')
}
func gnomeB(v bool) []byte {
	if v {
		return []byte{1, 0, 'b'}
	}
	return []byte{0, 0, 'b'}
}
func gnomeAS(list ...string) []byte {
	var b, ends []byte
	for _, s := range list {
		b = append(b, s...)
		b = append(b, 0)
		ends = append(ends, byte(len(b))) // one-byte offsets: small lists only
	}
	return append(append(b, ends...), 0, 'a', 's')
}

// gnomeGVDB writes a GVDB file with flat full-name keys in one table and,
// when locks is not nil, a ".locks" table.
func gnomeGVDB(vals map[string][]byte, locks []string) []byte {
	type item struct {
		name string
		typ  byte
		val  []byte
	}
	var root []item
	names := make([]string, 0, len(vals))
	for k := range vals {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		root = append(root, item{k, 'v', vals[k]})
	}
	var lockItems []item
	for _, k := range locks {
		lockItems = append(lockItems, item{k, 'v', gnomeB(true)})
	}
	if locks != nil {
		root = append(root, item{".locks", 'H', nil})
	}
	out := make([]byte, 24)
	copy(out, "GVariant")
	table := func(items []item) (start, end uint32, fill func()) {
		start = uint32(len(out))
		out = append(out, make([]byte, 8+4+24*len(items))...)
		end = uint32(len(out))
		binary.LittleEndian.PutUint32(out[start+4:], 1) // one bucket
		return start, end, func() {
			for i, it := range items {
				at := start + 12 + uint32(24*i)
				ks := uint32(len(out))
				out = append(out, it.name...)
				for len(out)%8 != 0 {
					out = append(out, 0)
				}
				vs := uint32(len(out))
				out = append(out, it.val...)
				binary.LittleEndian.PutUint32(out[at+4:], gvdbNoParent)
				binary.LittleEndian.PutUint32(out[at+8:], ks)
				binary.LittleEndian.PutUint16(out[at+12:], uint16(len(it.name)))
				out[at+14] = it.typ
				binary.LittleEndian.PutUint32(out[at+16:], vs)
				binary.LittleEndian.PutUint32(out[at+20:], uint32(len(out)))
			}
		}
	}
	rs, re, fillRoot := table(root)
	binary.LittleEndian.PutUint32(out[16:], rs)
	binary.LittleEndian.PutUint32(out[20:], re)
	fillRoot()
	if locks != nil {
		for len(out)%8 != 0 {
			out = append(out, 0)
		}
		ls, le, fillLocks := table(lockItems)
		fillLocks()
		at := rs + 12 + uint32(24*(len(root)-1))
		binary.LittleEndian.PutUint32(out[at+16:], ls)
		binary.LittleEndian.PutUint32(out[at+20:], le)
	}
	return out
}

func gnomeWrite(t *testing.T, path string, data []byte, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestSysproxyGVDBRealFile(t *testing.T) {
	data, err := os.ReadFile("testdata/dconf-user")
	if err != nil {
		t.Fatal(err)
	}
	tbl, ok := gvdbOpen(data)
	if !ok {
		t.Fatal("not opened")
	}
	if typ, b, ok := tbl.value("/system/proxy/mode"); !ok || typ != "s" {
		t.Fatalf("mode: %q %v", typ, ok)
	} else if s, _ := gvString(b); s != "manual" {
		t.Errorf("mode %q", s)
	}
	if _, b, _ := tbl.value("/system/proxy/http/port"); true {
		if n, ok := gvInt32(b); !ok || n != 3128 {
			t.Errorf("port %d %v", n, ok)
		}
	}
	if _, b, _ := tbl.value("/system/proxy/ignore-hosts"); true {
		if l, ok := gvStrings(b); !ok || len(l) != 4 || l[1] != "*.corp.example" || l[3] != "::1" {
			t.Errorf("ignore-hosts %q %v", l, ok)
		}
	}
	for _, miss := range []string{"/system/proxy/", "mode", "/system/proxy/http/nope", "/org/gnome/desktop/interface/clock"} {
		if _, _, ok := tbl.value(miss); ok {
			t.Errorf("%s found", miss)
		}
	}

	dir := t.TempDir()
	gnomeWrite(t, filepath.Join(dir, "cfg", "dconf", "user"), data, time.Now())
	env := map[string]string{"XDG_CONFIG_HOME": filepath.Join(dir, "cfg")}
	r := newDconf(dir, func(k string) string { return env[k] }, -1)
	g := r.settings()
	if !g.manual() || sysproxyStr(g.http) != "http://ann:p%40ss@proxy.example:3128" || g.https != nil || sysproxyStr(g.socks) != "socks5://socks.example:1080" {
		t.Fatalf("settings %+v", g)
	}
	for _, c := range []struct{ url, want string }{
		{"http://a.example/", "http://ann:p%40ss@proxy.example:3128"},
		{"https://a.example/", "http://ann:p%40ss@proxy.example:3128"}, // no https proxy: the http one
		{"ftp://a.example/", "socks5://socks.example:1080"},
		{"http://corp.example/", "direct"},
		{"http://x.corp.example/", "direct"},
		{"http://10.1.2.3/", "direct"},
		{"http://localhost.example/", "http://ann:p%40ss@proxy.example:3128"},
	} {
		if got := sysproxyStr(g.proxy(sysproxyURL(t, c.url))); got != c.want {
			t.Errorf("%s: %s, want %s", c.url, got, c.want)
		}
	}
}

func TestSysproxyDconfProfileAndLocks(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	env := map[string]string{"HOME": home, "XDG_CONFIG_HOME": "relative"}
	getenv := func(k string) string { return env[k] }
	t0 := time.Now().Add(-time.Hour)
	gnomeWrite(t, filepath.Join(root, "etc/dconf/profile/user"), []byte("# site\nuser-db:user\nservice-db:x\nsystem-db:site\nsystem-db:../evil\n"), t0)
	gnomeWrite(t, filepath.Join(home, ".config/dconf/user"), gnomeGVDB(map[string][]byte{
		"/system/proxy/mode":       gnomeS("manual"),
		"/system/proxy/http/host":  gnomeS("user-proxy"),
		"/system/proxy/http/port":  gnomeI(1),
		"/system/proxy/https/host": gnomeS("user-secure"),
		"/system/proxy/https/port": gnomeI(2),
	}, nil), t0)
	gnomeWrite(t, filepath.Join(root, "etc/dconf/db/site"), gnomeGVDB(map[string][]byte{
		"/system/proxy/http/host":    gnomeS("site-proxy"),
		"/system/proxy/https/host":   gnomeS("site-secure"),
		"/system/proxy/ignore-hosts": gnomeAS(".a.example", "*.b.example", "c.example", "*x*.example"),
	}, []string{"/system/proxy/http/host"}), t0)
	r := newDconf(root, getenv, -1)
	if len(r.dbs) != 2 {
		t.Fatalf("dbs %d", len(r.dbs))
	}
	g := r.settings()
	// http/host is locked by the system database; https/host is not.
	if sysproxyStr(g.http) != "http://site-proxy:1" || sysproxyStr(g.https) != "http://user-secure:2" {
		t.Errorf("locks: %s %s", sysproxyStr(g.http), sysproxyStr(g.https))
	}
	for _, h := range []string{"a.example", "w.a.example", "b.example", "w.b.example", "c.example", "w.c.example"} {
		if p := g.proxy(sysproxyURL(t, "http://"+h+"/")); p != nil {
			t.Errorf("%s proxied", h)
		}
	}
	// "*" elsewhere than in front is no wildcard to GLib.
	if g.proxy(sysproxyURL(t, "http://axb.example/")) == nil {
		t.Error("axb.example bypassed")
	}
	// A changed user database is read again; a removed one is dropped.
	gnomeWrite(t, filepath.Join(home, ".config/dconf/user"), gnomeGVDB(map[string][]byte{
		"/system/proxy/mode":           gnomeS("auto"),
		"/system/proxy/autoconfig-url": gnomeS("http://pac/x.pac"),
	}, nil), t0.Add(time.Second))
	if g := r.settings(); !g.auto() || g.pac != "http://pac/x.pac" {
		t.Errorf("not reread: %+v", g)
	}
	os.Remove(filepath.Join(home, ".config/dconf/user"))
	if g := r.settings(); g.mode != "none" {
		t.Errorf("removed: %+v", g)
	}

	// Where the profile is found. dconf is read only on Unix
	// (desktop_unix.go), and these are Unix paths: on Windows "/rt" is
	// not absolute.
	if runtime.GOOS == "windows" {
		t.Skip("dconf profile lookup uses Unix absolute paths; dconf is not read on Windows")
	}
	gnomeWrite(t, filepath.Join(root, "etc/dconf/profile/custom"), []byte("file-db:/f/db\n"), t0)
	gnomeWrite(t, filepath.Join(root, "run/dconf/user/42"), []byte("system-db:mandatory\n"), t0)
	gnomeWrite(t, filepath.Join(root, "rt/dconf.profile"), []byte("system-db:runtime\n"), t0)
	gnomeWrite(t, filepath.Join(root, "data/dconf/profile/named"), []byte("system-db:named\n"), t0)
	for _, c := range []struct {
		env  map[string]string
		uid  int
		want string
	}{
		{map[string]string{"DCONF_PROFILE": "custom"}, 42, filepath.Join(root, "f/db")},
		{map[string]string{"DCONF_PROFILE": "named", "XDG_DATA_DIRS": "/nope:/data"}, 42, filepath.Join(root, "etc/dconf/db/named")},
		{map[string]string{"DCONF_PROFILE": "/rt/dconf.profile"}, 42, filepath.Join(root, "etc/dconf/db/runtime")},
		{map[string]string{"XDG_RUNTIME_DIR": "/rt"}, 42, filepath.Join(root, "etc/dconf/db/mandatory")},
		{map[string]string{"XDG_RUNTIME_DIR": "/rt"}, 7, filepath.Join(root, "etc/dconf/db/runtime")},
		{map[string]string{"DCONF_PROFILE": "missing", "HOME": "/h"}, 7, filepath.Join("/h", ".config/dconf/user")},
		{map[string]string{"DCONF_PROFILE": "../x", "HOME": "/h"}, 7, filepath.Join("/h", ".config/dconf/user")},
	} {
		r := newDconf(root, func(k string) string { return c.env[k] }, c.uid)
		if len(r.dbs) != 1 || r.dbs[0].path != c.want {
			var got []string
			for _, db := range r.dbs {
				got = append(got, db.path)
			}
			t.Errorf("%v uid %d: %q, want %s", c.env, c.uid, got, c.want)
		}
	}
}

func TestSysproxyGNOMEProxy(t *testing.T) {
	for _, c := range []struct {
		host string
		port int32
		want string
	}{
		{"p", 8080, "http://p:8080"},
		{"", 8080, "direct"},
		{"p", 0, "direct"},
		{"p", 70000, "direct"},
		{"http://p/", 1, "http://p:1"},
		{"::1", 3, "http://[::1]:3"},
		{"[fe80::1]", 3, "http://[fe80::1]:3"},
	} {
		if got := sysproxyStr(gnomeProxy(c.host, c.port, "http")); got != c.want {
			t.Errorf("%q %d: %s", c.host, c.port, got)
		}
	}
	env := map[string]string{"XDG_CURRENT_DESKTOP": "ubuntu:GNOME"}
	getenv := func(k string) string { return env[k] }
	if !isGNOME(getenv) {
		t.Error("ubuntu:GNOME")
	}
	env["XDG_CURRENT_DESKTOP"] = "XFCE"
	if isGNOME(getenv) {
		t.Error("XFCE")
	}
}

func TestSysproxyGVariantStrings(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
		ok   bool
	}{
		{"", nil, true},
		{"a\x00bc\x00\x02\x05", []string{"a", "bc"}, true},
		{"a\x00\x02", []string{"a"}, true},
		{"a\x00\x09", nil, false},          // offset table past the end
		{"ab\x00\x01", nil, false},         // element without its NUL
		{"a\x00b\x00\x04\x02", nil, false}, // offsets going back
		{"\xff\x00\x02", nil, false},       // not UTF-8
		{"\x00\x00", nil, false},           // offset table past the end
	} {
		got, ok := gvStrings([]byte(c.in))
		if ok != c.ok || len(got) != len(c.want) {
			t.Errorf("%q: %q %v", c.in, got, ok)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%q: %q", c.in, got)
			}
		}
	}
	// Two-byte offsets.
	long := string(make([]byte, 300))[:0]
	for range 30 {
		long += "0123456789\x00"
	}
	b := []byte(long)
	for i := 1; i <= 30; i++ {
		b = binary.LittleEndian.AppendUint16(b, uint16(11*i))
	}
	if l, ok := gvStrings(b); !ok || len(l) != 30 || l[29] != "0123456789" {
		t.Errorf("two-byte offsets: %d %v", len(l), ok)
	}
	// Two-byte offsets whose table (257 to 260) is not a whole number of
	// offsets: one string of 257 bytes, its end offset 0x0101, a stray
	// byte, and the last offset (0x0101, the table's start). Without
	// the check the reader would read the third offset past the end.
	odd := append([]byte(strings.Repeat("x", 256)), 0, 0x01, 0x01, 0x01)
	if l, ok := gvStrings(odd); ok {
		t.Errorf("ragged offset table: %q", l)
	}
}

func FuzzSysproxyGVDB(f *testing.F) {
	if data, err := os.ReadFile("testdata/dconf-user"); err == nil {
		f.Add(data)
	}
	f.Add(gnomeGVDB(map[string][]byte{"/system/proxy/mode": gnomeS("manual"), "/system/proxy/ignore-hosts": gnomeAS("a", "b")}, []string{"/x"}))
	f.Fuzz(func(t *testing.T, data []byte) {
		tbl, ok := gvdbOpen(data)
		if !ok {
			return
		}
		for _, k := range []string{"/system/proxy/mode", "/system/proxy/ignore-hosts", "/system/proxy/http/port"} {
			if typ, b, ok := tbl.value(k); ok {
				switch typ {
				case "s":
					gvString(b)
				case "as":
					gvStrings(b)
				case "i":
					gvInt32(b)
				}
			}
		}
		if l, ok := tbl.table(".locks"); ok {
			l.has("/system/proxy/mode")
		}
	})
}

func TestSysproxyMacSettings(t *testing.T) {
	m := macSettings{
		httpOn: true, httpHost: "web", httpPort: 8080,
		httpsOn: true, httpsHost: "secure", httpsPort: 8443,
		socksOn: true, socksHost: "sock", socksPort: 1080,
		exceptions:    macExceptions([]string{"*.local", "169.254/16", "Example.COM", "fd00::/8"}),
		excludeSimple: true,
	}
	for _, c := range []struct {
		url, want string
		ok        bool
	}{
		{"http://a.example/", "http://web:8080", true},
		{"https://a.example/", "http://secure:8443", true},
		{"ftp://a.example/", "socks5://sock:1080", true},
		{"http://example.com/", "direct", true},
		{"http://www.example.com/", "http://web:8080", true}, // a name is that host only
		{"http://printer.local/", "direct", true},
		{"http://169.254.3.4/", "direct", true},
		{"http://[fd00::5]/", "direct", true},
		{"http://intranet/", "direct", true},
	} {
		p, ok := m.proxy(sysproxyURL(t, c.url))
		if sysproxyStr(p) != c.want || ok != c.ok {
			t.Errorf("%s: %s %v", c.url, sysproxyStr(p), ok)
		}
	}
	if st := m.status(); st != (Status{Source: SourceMacOS}) {
		t.Errorf("status %+v", st)
	}
	// Only a secure web proxy: http goes direct, decided.
	m2 := macSettings{httpsOn: true, httpsHost: "secure", httpsPort: 1}
	if p, ok := m2.proxy(sysproxyURL(t, "http://a.example/")); p != nil || !ok {
		t.Errorf("http with https proxy only: %s %v", sysproxyStr(p), ok)
	}
	// Turned off, or empty: undecided.
	for _, m := range []macSettings{{}, {httpHost: "web", httpPort: 1}, {httpOn: true}} {
		if _, ok := m.proxy(sysproxyURL(t, "http://a.example/")); ok || m.status() != (Status{}) {
			t.Errorf("%+v decided", m)
		}
	}
	// PAC and WPAD are reported, not evaluated.
	m.pacOn, m.pacURL = true, "http://wpad/x.pac"
	if _, ok := m.proxy(sysproxyURL(t, "http://a.example/")); ok {
		t.Error("PAC decided")
	}
	if st := m.status(); st != (Status{Source: SourceMacOS, UnresolvedPAC: true, PACURL: "http://wpad/x.pac"}) {
		t.Errorf("PAC status %+v", st)
	}
	m.pacOn, m.wpad = false, true
	if st := m.status(); st != (Status{Source: SourceMacOS, UnresolvedPAC: true}) {
		t.Errorf("WPAD status %+v", st)
	}
	if p := macProxy(true, "fe80::1", 0, "http"); sysproxyStr(p) != "http://[fe80::1]" {
		t.Errorf("IPv6 without port: %s", sysproxyStr(p))
	}
}

// gvdbItem is one item for gvdbChain: its own key, its parent's index
// (-1 for none), type and value.
type gvdbItem struct {
	key    string
	parent int
	typ    byte
	val    []byte
}

// gvdbChain writes a GVDB file with one table holding items as given,
// parents included, as dconf writes them.
func gvdbChain(items []gvdbItem) []byte {
	out := make([]byte, 24)
	copy(out, "GVariant")
	start := uint32(len(out))
	out = append(out, make([]byte, 8+4+24*len(items))...)
	end := uint32(len(out))
	binary.LittleEndian.PutUint32(out[start+4:], 1)
	binary.LittleEndian.PutUint32(out[16:], start)
	binary.LittleEndian.PutUint32(out[20:], end)
	for i, it := range items {
		at := start + 12 + uint32(24*i)
		ks := uint32(len(out))
		out = append(out, it.key...)
		vs := uint32(len(out))
		out = append(out, it.val...)
		parent := uint32(gvdbNoParent)
		if it.parent >= 0 {
			parent = uint32(it.parent)
		}
		binary.LittleEndian.PutUint32(out[at+4:], parent)
		binary.LittleEndian.PutUint32(out[at+8:], ks)
		binary.LittleEndian.PutUint16(out[at+12:], uint16(len(it.key)))
		out[at+14] = it.typ
		binary.LittleEndian.PutUint32(out[at+16:], vs)
		binary.LittleEndian.PutUint32(out[at+20:], uint32(len(out)))
	}
	return out
}

func TestSysproxyGVDBParentChains(t *testing.T) {
	data := gvdbChain([]gvdbItem{
		0: {"mode", 2, 'v', gnomeS("manual")}, // child before its parents
		1: {"/", -1, 'L', nil},
		2: {"proxy/", 3, 'L', nil},
		3: {"system/", 1, 'L', nil},
		// "system/" with no "/" root: its chain spells "system/proxy/port",
		// a suffix of the key looked up but not the key.
		4: {"system/", -1, 'L', nil},
		5: {"proxy/", 4, 'L', nil},
		6: {"port", 5, 'v', gnomeI(3128)},
		// A cycle, a parent out of range, and a duplicate name (the
		// first item wins).
		7:  {"a", 8, 'v', gnomeS("x")},
		8:  {"b", 7, 'v', gnomeS("y")},
		9:  {"c", 99, 'v', gnomeS("z")},
		10: {"mode", 2, 'v', gnomeS("auto")},
	})
	tbl, ok := gvdbOpen(data)
	if !ok {
		t.Fatal("open")
	}
	if typ, b, ok := tbl.value("/system/proxy/mode"); !ok || typ != "s" || string(b) != "manual\x00" {
		t.Errorf("mode: %q %q %v", typ, b, ok)
	}
	if _, _, ok := tbl.value("/system/proxy/port"); ok {
		t.Error("found /system/proxy/port through a chain without the root")
	}
	if _, _, ok := tbl.value("system/proxy/port"); !ok {
		t.Error("system/proxy/port not found")
	}
	for _, k := range []string{"a", "b", "ba", "ab", "c", "/system/proxy/", "/system/proxy"} {
		if _, _, ok := tbl.value(k); ok {
			t.Errorf("found %q", k)
		}
	}
	if !tbl.has("/system/proxy/") {
		t.Error("directory item /system/proxy/ not indexed")
	}
}

func TestSysproxyGVDBLimits(t *testing.T) {
	// A chain exactly gvdbMaxDepth deep is found; one deeper is not.
	deep := func(n int) []byte {
		items := make([]gvdbItem, n)
		for i := range items {
			items[i] = gvdbItem{"k/", i - 1, 'L', nil}
		}
		items[n-1] = gvdbItem{"leaf", n - 2, 'v', gnomeS("x")}
		return gvdbChain(items)
	}
	name := func(n int) string { return strings.Repeat("k/", n-1) + "leaf" }
	for _, c := range []struct {
		n    int
		want bool
	}{{gvdbMaxDepth, true}, {gvdbMaxDepth + 1, false}} {
		tbl, ok := gvdbOpen(deep(c.n))
		if !ok {
			t.Fatalf("open depth %d", c.n)
		}
		if _, _, ok := tbl.value(name(c.n)); ok != c.want {
			t.Errorf("depth %d: found %v", c.n, ok)
		}
	}
	// A chain past the limit leaves its shallow ancestors valid, even when
	// the deep child is stored first (the walk starts there).
	{
		n := gvdbMaxDepth + 3
		items := make([]gvdbItem, n)
		items[0] = gvdbItem{"leaf", 1, 'v', gnomeS("x")}
		for i := 1; i < n; i++ {
			items[i] = gvdbItem{"k/", i + 1, 'L', nil}
		}
		items[n-1].parent = -1
		tbl, ok := gvdbOpen(gvdbChain(items))
		if !ok {
			t.Fatal("open over-deep chain")
		}
		if !tbl.has(strings.Repeat("k/", gvdbMaxDepth)) {
			t.Error("valid ancestor at gvdbMaxDepth left out")
		}
		if tbl.has(strings.Repeat("k/", gvdbMaxDepth+1)) {
			t.Error("item past gvdbMaxDepth indexed")
		}
	}
	// A name longer than gvdbMaxName is left out.
	long := strings.Repeat("x", gvdbMaxName+1)
	tbl, ok := gvdbOpen(gvdbChain([]gvdbItem{{long, -1, 'v', gnomeS("x")}, {long[1:], -1, 'v', gnomeS("y")}}))
	if !ok || tbl.has(long) || !tbl.has(long[1:]) {
		t.Errorf("long names: open %v, has long %v, has max %v", ok, tbl.has(long), tbl.has(long[1:]))
	}
	// Too many items: the table is refused.
	items := make([]gvdbItem, gvdbMaxItems+1)
	for i := range items {
		items[i] = gvdbItem{"", -1, 'L', nil}
	}
	if _, ok := gvdbOpen(gvdbChain(items)); ok {
		t.Error("opened a table with too many items")
	}
	// Names past gvdbMaxNameBytes in all: refused.
	items = items[:gvdbMaxNameBytes/gvdbMaxName+1]
	for i := range items {
		items[i] = gvdbItem{long[1:], -1, 'L', nil}
	}
	if _, ok := gvdbOpen(gvdbChain(items)); ok {
		t.Error("opened a table with too many name bytes")
	}
}

func TestSysproxyGNOMEProxyIsACopy(t *testing.T) {
	g := gnomeSettings{mode: "manual", http: gnomeProxy("proxy.example", 3128, "http")}
	u, _ := url.Parse("http://example.com/")
	p := g.proxy(u)
	p.Host = "evil.example:1"
	if g.proxy(u).Host != "proxy.example:3128" {
		t.Errorf("cached proxy changed: %s", g.proxy(u).Redacted())
	}
}

// The answers GLib 2.80's GNOME proxy resolver gave for each
// ignore-hosts entry: the hosts it sent direct, and ones it did not.
func TestSysproxyGNOMEIgnore(t *testing.T) {
	for _, c := range []struct {
		entry           string
		direct, proxied []string
	}{
		{"example.com", []string{"http://example.com/", "http://sub.example.com/", "https://EXAMPLE.com:8080/"}, []string{"http://notexample.com/", "http://example.com./"}},
		{".example.com", []string{"http://example.com/", "http://a.example.com/"}, []string{"http://notexample.com/"}},
		{"*.EXAMPLE.com", []string{"http://example.com/", "http://a.example.com/"}, []string{"http://notexample.com/"}},
		{"example.com.", nil, []string{"http://example.com/"}},
		{" example.com ", nil, []string{"http://example.com/"}},
		{"*", nil, []string{"http://a.test/"}},
		{"<local>", nil, []string{"http://plainname/"}},
		{"*example.com", nil, []string{"http://example.com/"}},
		{"192.168.1.*", nil, []string{"http://192.168.1.5/"}},
		{"http://example.com", nil, []string{"http://example.com/"}},
		{"10.0.0.0/8", []string{"http://10.1.2.3/"}, []string{"http://11.1.2.3/", "http://[::ffff:10.1.2.3]/", "http://10.x.test/"}},
		{"10.1.2.3/8", nil, []string{"http://10.1.2.3/"}},
		{"2.3", []string{"http://2.3/", "http://10.1.2.3/"}, nil}, // names match addresses too
		{"2001:0db8:0:0:0:0:0:1", []string{"http://[2001:db8::1]/", "http://[2001:DB8:0::1]/"}, []string{"http://[2001:db8::2]/"}},
		{"2001:db8::/32", []string{"https://[2001:db8::1]/"}, []string{"http://[2001:db9::1]/"}},
		{"[::2]", nil, []string{"http://[::2]/"}},
		{"[2001:db8::1]:80", []string{"http://[2001:db8::1]:80/"}, []string{"http://[2001:db8::1]/"}},
		{"10.1.2.3:8080", []string{"http://10.1.2.3:8080/"}, []string{"http://10.1.2.3/"}},
		{"example.com:8080", []string{"http://example.com:8080/", "http://a.example.com:8080/"}, []string{"http://example.com/"}},
		{".example.com:443", []string{"https://example.com:443/"}, []string{"https://example.com/"}},
		{"example.com:", []string{"http://example.com/", "http://example.com:1/"}, nil},
		{"example.com:abc", nil, []string{"http://example.com/"}},
		{"xn--bcher-kva.test", []string{"http://bücher.test/", "http://xn--bcher-kva.test/"}, nil},
		{"bücher.test", nil, []string{"http://bücher.test/"}},
	} {
		ig := parseGNOMEIgnore([]string{c.entry})
		for _, u := range c.direct {
			if !ig.match(sysproxyURL(t, u)) {
				t.Errorf("%q: %s proxied", c.entry, u)
			}
		}
		for _, u := range c.proxied {
			if ig.match(sysproxyURL(t, u)) {
				t.Errorf("%q: %s direct", c.entry, u)
			}
		}
	}
}

// Which proxy serves which scheme, again as GLib answered.
func TestSysproxyGNOMESchemes(t *testing.T) {
	h, s, k := proxyURL("h:1", "http"), proxyURL("s:2", "http"), proxyURL("k:3", "socks5")
	for _, c := range []struct {
		name string
		g    gnomeSettings
		want map[string]string
	}{
		{"http", gnomeSettings{http: h}, map[string]string{"http": "http://h:1", "https": "http://h:1", "ws": "http://h:1", "wss": "http://h:1", "ftp": "http://h:1"}},
		{"https", gnomeSettings{https: s}, map[string]string{"http": "direct", "https": "http://s:2", "wss": "direct"}},
		{"all", gnomeSettings{http: h, https: s, socks: k}, map[string]string{"http": "http://h:1", "https": "http://s:2", "ws": "socks5://k:3", "wss": "socks5://k:3", "ftp": "socks5://k:3"}},
		{"ftp proxy", gnomeSettings{http: h, socks: k, ftp: true}, map[string]string{"ftp": "direct", "http": "http://h:1"}},
	} {
		for scheme, want := range c.want {
			if got := sysproxyStr(c.g.proxy(sysproxyURL(t, scheme+"://a.test/"))); got != want {
				t.Errorf("%s: %s: %s, want %s", c.name, scheme, got, want)
			}
		}
	}
}

// A port of 0 is no proxy, and a URL written into GNOME's host setting
// comes back from the portal with two schemes, which names none either.
func TestSysproxyUnusableProxy(t *testing.T) {
	for _, s := range []string{"http://h:0", "h:0", "http://http://h.test/:5", "socks://socks://k.test:3"} {
		if p := proxyURL(s, "http"); p != nil {
			t.Errorf("proxyURL(%q) = %s", s, p)
		}
	}
}
