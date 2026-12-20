//go:build unix && !darwin

package sysproxy

import (
	"context"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const (
	portalName  = "org.freedesktop.portal.Desktop"
	portalPath  = "/org/freedesktop/portal/desktop"
	portalIface = "org.freedesktop.portal.ProxyResolver"
)

// unixDesktop reads KDE's settings on a KDE session and asks the portal.
type unixDesktop struct {
	kdePath string // empty when not a KDE session
	getenv  func(string) string
	bus     *dbus.Client // nil without a portal ProxyResolver
	gnome   *dconfReader // GNOME's settings, when on GNOME without the portal

	mu      sync.Mutex
	kdeMod  time.Time
	kdeSize int64
	kde     kdeSettings
}

func openDesktop(ctx context.Context, getenv func(string) string, timeout time.Duration) desktop {
	d := &unixDesktop{getenv: getenv, kdePath: kdeFile(getenv)}
	bus, err := dbus.SessionClientContext(ctx)
	if err == nil {
		if _, err := bus.GetProperty(ctx, portalName, portalPath, portalIface, "version"); err != nil {
			bus.Close()
		} else {
			d.bus = bus
		}
	}
	if d.bus == nil && d.kdePath == "" && isGNOME(getenv) {
		d.gnome = newDconf("", getenv, os.Getuid())
	}
	return d
}

// kdeFile returns the kioslaverc path on a KDE session, else "".
func kdeFile(getenv func(string) string) string {
	kde := false
	for _, s := range strings.Split(getenv("XDG_CURRENT_DESKTOP"), ":") {
		kde = kde || strings.EqualFold(s, "KDE")
	}
	if !kde {
		return ""
	}
	dir := getenv("XDG_CONFIG_HOME")
	if dir == "" || !filepath.IsAbs(dir) {
		home := getenv("HOME")
		if home == "" {
			return ""
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "kioslaverc")
}

// settings returns KDE's settings, read again when the file changed.
func (d *unixDesktop) settings() kdeSettings {
	if d.kdePath == "" {
		return kdeSettings{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	fi, err := os.Stat(d.kdePath)
	if err != nil {
		d.kde, d.kdeMod, d.kdeSize = kdeSettings{}, time.Time{}, 0
		return d.kde
	}
	if fi.ModTime().Equal(d.kdeMod) && fi.Size() == d.kdeSize {
		return d.kde
	}
	f, err := os.Open(d.kdePath)
	if err != nil {
		return kdeSettings{}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxKDEFile))
	f.Close()
	if err != nil {
		return kdeSettings{}
	}
	d.kde, d.kdeMod, d.kdeSize = parseKDE(data, d.getenv), fi.ModTime(), fi.Size()
	return d.kde
}

func (d *unixDesktop) proxy(ctx context.Context, u *url.URL) (*url.URL, bool) {
	if k := d.settings(); k.manual() {
		return k.proxy(u), true
	}
	if d.gnome != nil {
		if g := d.gnome.settings(); g.manual() {
			return g.proxy(u), true
		}
	}
	if d.bus == nil {
		return nil, false
	}
	vs, err := d.bus.Call(ctx, portalName, portalPath, portalIface, "Lookup", "s", requestURL(u))
	if err != nil || len(vs) == 0 {
		return nil, false
	}
	list, _ := vs[0].([]string)
	return portalProxy(list)
}

// portalProxy picks the first proxy Transport can use from the portal's
// answer ("direct://", "http://host:port", "socks://host:port", ...).
// "direct://" first, or nothing usable, leaves the request undecided.
func portalProxy(list []string) (*url.URL, bool) {
	for _, s := range list {
		if strings.HasPrefix(s, "direct:") {
			return nil, false
		}
		if p := proxyURL(s, "http"); p != nil {
			return p, true
		}
	}
	return nil, false
}

func (d *unixDesktop) status() Status {
	k := d.settings()
	switch {
	case k.manual():
		return Status{Source: SourceKDE}
	case k.auto():
		st := Status{Source: SourceKDE, UnresolvedPAC: d.bus == nil}
		if st.UnresolvedPAC && k.typ == kdePAC {
			st.PACURL = k.pac
		}
		return st
	case d.bus != nil:
		return Status{Source: SourcePortal}
	case d.gnome != nil:
		switch g := d.gnome.settings(); {
		case g.manual():
			return Status{Source: SourceGNOME}
		case g.auto():
			return Status{Source: SourceGNOME, UnresolvedPAC: true, PACURL: g.pac}
		}
	}
	return Status{}
}

func (d *unixDesktop) close() {
	if d.bus != nil {
		d.bus.Close()
	}
}
