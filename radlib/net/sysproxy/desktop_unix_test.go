//go:build unix && !darwin

package sysproxy

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

func TestSysproxyKDEFile(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"XDG_CURRENT_DESKTOP": "ubuntu:KDE", "XDG_CONFIG_HOME": dir}
	getenv := func(k string) string { return env[k] }
	path := filepath.Join(dir, "kioslaverc")
	if kdeFile(getenv) != path {
		t.Fatalf("kdeFile = %q", kdeFile(getenv))
	}
	d := &unixDesktop{getenv: getenv, kdePath: kdeFile(getenv)}
	u := sysproxyURL(t, "http://a.b/")
	if _, ok := d.proxy(context.Background(), u); ok || d.status() != (Status{}) {
		t.Fatal("no file, but decided")
	}
	write := func(s string, mod time.Time) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Now().Add(-time.Hour)
	write("[Proxy Settings]\nProxyType=1\nhttpProxy=http://p1:1\n", t0)
	if p, ok := d.proxy(context.Background(), u); !ok || sysproxyStr(p) != "http://p1:1" {
		t.Errorf("manual: %s %v", sysproxyStr(p), ok)
	}
	if st := d.status(); st != (Status{Source: SourceKDE}) {
		t.Errorf("status %+v", st)
	}
	// Changed file, same size: the time stamp tells.
	write("[Proxy Settings]\nProxyType=1\nhttpProxy=http://p2:2\n", t0.Add(time.Second))
	if p, _ := d.proxy(context.Background(), u); sysproxyStr(p) != "http://p2:2" {
		t.Errorf("not reread: %s", sysproxyStr(p))
	}
	write("[Proxy Settings]\nProxyType=2\nProxy Config Script=http://wpad/x.pac\n", t0.Add(2*time.Second))
	if _, ok := d.proxy(context.Background(), u); ok {
		t.Error("PAC without portal decided")
	}
	if st := d.status(); st != (Status{Source: SourceKDE, UnresolvedPAC: true, PACURL: "http://wpad/x.pac"}) {
		t.Errorf("status %+v", st)
	}
	os.Remove(path)
	if d.status() != (Status{}) {
		t.Error("removed file still read")
	}
	env["XDG_CURRENT_DESKTOP"] = "GNOME"
	if kdeFile(getenv) != "" {
		t.Error("KDE file read on GNOME")
	}
	env["XDG_CURRENT_DESKTOP"], env["XDG_CONFIG_HOME"], env["HOME"] = "KDE", "relative", dir
	if kdeFile(getenv) != filepath.Join(dir, ".config", "kioslaverc") {
		t.Errorf("HOME fallback: %q", kdeFile(getenv))
	}
}

func TestSysproxyPortalProxy(t *testing.T) {
	for _, c := range []struct {
		list []string
		want string
		ok   bool
	}{
		{[]string{"http://p:1", "direct://"}, "http://p:1", true},
		{[]string{"socks4://s:1", "socks://s:2"}, "socks5://s:2", true},
		{[]string{"direct://"}, "direct", false},
		{[]string{"direct://", "http://p:1"}, "direct", false},
		{nil, "direct", false},
	} {
		p, ok := portalProxy(c.list)
		if sysproxyStr(p) != c.want || ok != c.ok {
			t.Errorf("%q: %s %v", c.list, sysproxyStr(p), ok)
		}
	}
}

func TestSysproxyPortal(t *testing.T) {
	testutil.StartBus(t, "DBUS_SESSION_BUS_ADDRESS")
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	var mu sync.Mutex // asked is written on the bus goroutine
	var asked []string
	bus.Export(portalPath, portalIface, &dbus.Interface{
		Methods: map[string]dbus.Method{
			"Lookup": {In: "s", Out: "as", Call: func(_ *dbus.Message, args []any) ([]any, error) {
				u, _ := args[0].(string)
				mu.Lock()
				asked = append(asked, u)
				mu.Unlock()
				if u == "https://direct.example/" {
					return []any{[]string{"direct://"}}, nil
				}
				return []any{[]string{"http://corp-proxy:3128"}}, nil
			}},
		},
		Props: map[string]dbus.Prop{"version": {Sig: "u", Get: func() any { return uint32(1) }}},
	})
	if _, err := bus.RequestName(context.Background(), portalName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	getenv := func(string) string { return "" }
	r := newResolver(nil, getenv)
	r.env = func(*http.Request) (*url.URL, error) { return nil, nil }
	r.desk = openDesktop(context.Background(), getenv, r.timeout)
	defer r.Close()
	if st := r.Status(); st != (Status{Source: SourcePortal}) {
		t.Fatalf("status %+v", st)
	}
	req, _ := http.NewRequest("GET", "http://user:pw@site.example/x?q#frag", nil)
	if p, err := r.Proxy(req); err != nil || sysproxyStr(p) != "http://corp-proxy:3128" {
		t.Errorf("proxy %s %v", sysproxyStr(p), err)
	}
	req, _ = http.NewRequest("GET", "https://direct.example/reset/SECRET?access_token=SECRET", nil)
	if p, _ := r.Proxy(req); p != nil {
		t.Errorf("direct: %s", sysproxyStr(p))
	}
	mu.Lock()
	if len(asked) != 2 || asked[0] != "http://site.example/x?q" || asked[1] != "https://direct.example/" {
		t.Errorf("asked %q", asked)
	}
	mu.Unlock()
}

func TestSysproxyNoPortal(t *testing.T) {
	testutil.StartBus(t, "DBUS_SESSION_BUS_ADDRESS") // nobody owns the portal name
	d := openDesktop(context.Background(), func(string) string { return "" }, DefaultTimeout)
	defer d.close()
	if d.(*unixDesktop).bus != nil {
		t.Error("portal found on an empty bus")
	}
	if _, ok := d.proxy(context.Background(), sysproxyURL(t, "http://a.b/")); ok {
		t.Error("decided without settings")
	}
}

// TestSysproxyGNOMEWithoutPortal reads GNOME's settings from a dconf
// database when no portal answers, and only on a GNOME session.
func TestSysproxyGNOMEWithoutPortal(t *testing.T) {
	testutil.StartBus(t, "DBUS_SESSION_BUS_ADDRESS") // nobody owns the portal name
	dir := t.TempDir()
	data, err := os.ReadFile("testdata/dconf-user")
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-time.Hour)
	gnomeWrite(t, filepath.Join(dir, "profile"), []byte("user-db:user\n"), t0)
	gnomeWrite(t, filepath.Join(dir, "cfg/dconf/user"), data, t0)
	env := map[string]string{"XDG_CURRENT_DESKTOP": "GNOME", "DCONF_PROFILE": filepath.Join(dir, "profile"), "XDG_CONFIG_HOME": filepath.Join(dir, "cfg")}
	getenv := func(k string) string { return env[k] }
	d := openDesktop(context.Background(), getenv, DefaultTimeout)
	defer d.close()
	if p, ok := d.proxy(context.Background(), sysproxyURL(t, "http://a.example/")); !ok || sysproxyStr(p) != "http://ann:p%40ss@proxy.example:3128" {
		t.Errorf("proxy %s %v", sysproxyStr(p), ok)
	}
	if st := d.status(); st != (Status{Source: SourceGNOME}) {
		t.Errorf("status %+v", st)
	}
	gnomeWrite(t, filepath.Join(dir, "cfg/dconf/user"), gnomeGVDB(map[string][]byte{"/system/proxy/mode": gnomeS("auto")}, nil), t0.Add(time.Second))
	if _, ok := d.proxy(context.Background(), sysproxyURL(t, "http://a.example/")); ok {
		t.Error("auto decided")
	}
	if st := d.status(); st != (Status{Source: SourceGNOME, UnresolvedPAC: true}) {
		t.Errorf("auto status %+v", st)
	}
	env["XDG_CURRENT_DESKTOP"] = "XFCE"
	d2 := openDesktop(context.Background(), getenv, DefaultTimeout)
	defer d2.close()
	if d2.(*unixDesktop).gnome != nil {
		t.Error("dconf read outside GNOME")
	}
}
