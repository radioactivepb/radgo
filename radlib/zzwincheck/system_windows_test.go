package zzwincheck

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/net/sysproxy"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/idle"
	"git.radon.win/radon/radgo/radlib/sys/mimeinfo"
	"git.radon.win/radon/radgo/radlib/sys/netmon"
	"git.radon.win/radon/radgo/radlib/sys/power"
	"git.radon.win/radon/radgo/radlib/sys/sysinfo"
	"git.radon.win/radon/radgo/radlib/sys/volume"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// ieProxy reads which kinds of proxy the current user has set, straight
// from WinHTTP, without keeping any value.
func ieProxy() (wpad, pac, manual, perScheme, bypass, ok bool) {
	var c struct {
		autoDetect                  int32
		autoConfigURL, proxy, noFor *uint16
	}
	get := win32.NewDLL("winhttp.dll").Proc("WinHttpGetIEProxyConfigForCurrentUser")
	if r, _, _ := get.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
		return
	}
	set := func(p *uint16) bool { return p != nil && *p != 0 }
	if c.proxy != nil {
		perScheme = strings.Contains(win32.UTF16PtrToString(c.proxy), "=")
	}
	wpad, pac, manual, bypass, ok = c.autoDetect != 0, set(c.autoConfigURL), set(c.proxy), set(c.noFor), true
	for _, p := range []*uint16{c.autoConfigURL, c.proxy, c.noFor} {
		if p != nil {
			win32.GlobalFree(win32.Handle(unsafe.Pointer(p)))
		}
	}
	return
}

func TestSysProxyRead(t *testing.T) {
	isolated(t, 2*time.Minute, func(t *testing.T) {
		wpad, pac, manual, perScheme, bypass, ok := ieProxy()
		t.Logf("system settings (read directly): ok=%v auto-detect=%v PAC=%v manual=%v per-scheme=%v bypass-list=%v", ok, wpad, pac, manual, perScheme, bypass)
		env := os.Getenv("HTTP_PROXY") != "" || os.Getenv("HTTPS_PROXY") != ""
		t.Logf("proxy environment variables set: %v", env)

		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		r := sysproxy.New(ctx, nil)
		defer within(t, 40*time.Second, "Resolver.Close", func() { r.Close() })
		st := r.Status()
		t.Logf("Status: source=%q unresolvedPAC=%v PACURL-set=%v", st.Source, st.UnresolvedPAC, st.PACURL != "")
		want := sysproxy.SourceNone
		switch {
		case wpad || pac || manual:
			want = sysproxy.SourceWindows
		case env:
			want = sysproxy.SourceEnvironment
		}
		if st.Source != want {
			t.Errorf("Status.Source = %q, want %q", st.Source, want)
		}
		for _, url := range []string{"http://example.com/", "https://example.com/", "http://127.0.0.1/"} {
			req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			p, err := r.Proxy(req) // no request is sent to url
			took := time.Since(start).Round(time.Millisecond)
			switch {
			case err != nil:
				t.Errorf("Proxy(%s): an error after %v (text not logged: it can hold the proxy)", url, took)
			case p == nil:
				t.Logf("Proxy(%s): direct, after %v", url, took)
			default:
				t.Logf("Proxy(%s): a proxy, scheme %q, port set %v, credentials %v, after %v", url, p.Scheme, p.Port() != "", p.User != nil, took)
				if strings.Contains(url, "127.0.0.1") {
					t.Error("a loopback host got a proxy")
				}
			}
		}
	})
}

func TestMimeInfo(t *testing.T) {
	isolated(t, time.Minute, func(t *testing.T) {
		dir := t.TempDir()
		for _, c := range []struct{ ext, want, content string }{
			{".txt", "text/plain", "hello\n"},
			{".png", "image/png", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"},
			{".pdf", "application/pdf", "%PDF-1.7\n"},
		} {
			path := filepath.Join(dir, "sample"+c.ext)
			if err := os.WriteFile(path, []byte(c.content), 0o600); err != nil {
				t.Fatal(errText(err))
			}
			byName := mimeinfo.TypeOf("sample"+c.ext, nil)
			byFile, err := mimeinfo.TypeOfFile(path)
			t.Logf("%s: TypeOf=%q TypeOfFile=%q (err %s) Comment=%q IconNames=%q", c.ext, byName, byFile, errText(err),
				mimeinfo.Comment(c.want, "en"), mimeinfo.IconNames(c.want))
			if byName != c.want || byFile != c.want {
				t.Errorf("%s: type %q by name and %q by file, want %q", c.ext, byName, byFile, c.want)
			}
			if !mimeinfo.IsA(c.want, c.want) {
				t.Errorf("IsA(%q, %q) = false", c.want, c.want)
			}
		}
		t.Logf("MagicSize=%d; no extension, text content: %q", mimeinfo.MagicSize(), mimeinfo.TypeOf("noext", []byte("plain words\n")))
	})
}

// TestAssocRead calls only Default and IsDefault, which read.
func TestAssocRead(t *testing.T) {
	isolated(t, time.Minute, func(t *testing.T) {
		for _, m := range []string{"text/plain", "image/png", "application/pdf", "x-scheme-handler/https", "x-scheme-handler/mailto", "x-scheme-handler/zzwincheck-none"} {
			id, err := assoc.Default(m)
			t.Logf("Default(%q) = %q, err %s", m, id, errText(err))
			if err != nil {
				t.Errorf("Default(%q): %s", m, errText(err))
			}
			if strings.HasSuffix(m, "zzwincheck-none") && id != "" {
				t.Errorf("an unknown scheme has a default: %q", id)
			}
		}
		app := assoc.App{ID: "win.radon.zzwincheck", Name: "zzwincheck"}
		for _, c := range []struct {
			what  string
			types assoc.Types
		}{
			{"a file type", assoc.Types{Files: []assoc.FileType{{MIME: "application/pdf"}}}},
			{"a scheme", assoc.Types{Schemes: []string{"https"}}},
		} {
			is, err := assoc.IsDefault(app, c.types)
			t.Logf("IsDefault(never registered, %s) = %v, err %s", c.what, is, errText(err))
			if is || err != nil {
				t.Errorf("IsDefault = %v, %s; want false, nil", is, errText(err))
			}
		}
	})
}

func TestSysInfo(t *testing.T) {
	isolated(t, 2*time.Minute, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		// check reports err; optional means ErrUnsupported is an answer.
		check := func(what string, optional bool, err error) bool {
			switch {
			case err == nil:
				return true
			case optional && errors.Is(err, sysinfo.ErrUnsupported):
				t.Logf("%s: unsupported", what)
			default:
				t.Errorf("%s: %s", what, errText(err))
			}
			return false
		}
		if h, err := sysinfo.ReadHost(ctx); check("ReadHost", false, err) {
			t.Logf("Host: %+v", h)
		}
		if m, err := sysinfo.ReadMemory(ctx); check("ReadMemory", false, err) {
			t.Logf("Memory: %+v", m)
			if m.Total == 0 || m.Available > m.Total || m.Used > m.Total {
				t.Error("memory figures do not add up")
			}
		}
		if c, err := sysinfo.ReadCPU(ctx); check("ReadCPU", false, err) {
			t.Logf("CPU: %+v", c)
			if c.Cores <= 0 || c.Threads < c.Cores {
				t.Error("core and thread counts are wrong")
			}
		}
		if total, cores, err := sysinfo.ReadCPUTimes(ctx); check("ReadCPUTimes", false, err) {
			t.Logf("CPUTimes: total %+v, %d cores", total, len(cores))
		}
		if u, err := sysinfo.MeasureCPU(ctx, time.Second); check("MeasureCPU", false, err) {
			t.Logf("CPU usage over 1 s: total %.1f%%, per core %.0f", u.Total, u.PerCore)
			if u.Total < 0 || u.Total > 100 {
				t.Error("usage out of range")
			}
		}
		if d, err := sysinfo.ReadUptime(ctx); check("ReadUptime", false, err) {
			t.Log("Uptime:", d)
			if d <= 0 {
				t.Error("uptime is not positive")
			}
		}
		if l, err := sysinfo.ReadLoad(ctx); check("ReadLoad", true, err) {
			t.Logf("Load: %+v", l)
		}
		if d, err := sysinfo.ReadDiskIO(ctx); check("ReadDiskIO", true, err) {
			t.Logf("DiskIO: %d disk(s)", len(d))
			for i, x := range d {
				t.Logf("  disk %d: reads %d writes %d readBytes %d writeBytes %d busy %v", i, x.Reads, x.Writes, x.ReadBytes, x.WriteBytes, x.BusyTime)
			}
		}
		if n, err := sysinfo.ReadNetIO(ctx); check("ReadNetIO", true, err) {
			t.Logf("NetIO: %d interface(s), names not logged", len(n))
			for i, x := range n {
				t.Logf("  interface %d: recv %d sent %d bytes, errors %d/%d", i, x.RecvBytes, x.SentBytes, x.RecvErrors, x.SentErrors)
			}
		}
		if s, err := sysinfo.ReadSensors(ctx); check("ReadSensors", true, err) {
			t.Logf("Sensors: %d", len(s))
			for _, x := range s {
				t.Logf("  %v %q %.1f", x.Kind, x.Label, x.Value)
			}
		}
	})
}

// drain counts what a Watch channel sends for d, cancels, and waits for
// the channel to close.
func drain[E any](t *testing.T, ch <-chan E, d time.Duration, cancel func(), each func(E)) int {
	t.Helper()
	n := 0
	timer := time.After(d)
	for open := true; open; {
		select {
		case e, ok := <-ch:
			if !ok {
				t.Error("the channel closed before cancel")
				return n
			}
			n++
			if n <= 8 {
				each(e)
			}
		case <-timer:
			open = false
		}
	}
	cancel()
	closed := time.After(10 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return n
			}
		case <-closed:
			t.Error("the channel did not close within 10 s of cancel")
			return n
		}
	}
}

func TestVolumes(t *testing.T) {
	isolated(t, 2*time.Minute, func(t *testing.T) {
		vols, err := volume.List()
		if err != nil {
			t.Fatal("List:", errText(err))
		}
		mount := func(v volume.Volume) string {
			if len(v.MountPoint) <= 3 {
				return v.MountPoint
			}
			return "(folder or share)"
		}
		t.Logf("List: %d volume(s)", len(vols))
		for _, v := range vols {
			t.Logf("  %s type=%q readOnly=%v removable=%v network=%v system=%v label-set=%v", mount(v), v.Type, v.ReadOnly, v.Removable, v.Network, v.System, v.Label != "")
		}
		if len(vols) == 0 {
			t.Error("no volumes")
		}
		sp, err := volume.SpaceOf(os.TempDir())
		t.Logf("SpaceOf(temp): %+v, err %s", sp, errText(err))
		if err != nil || sp.Total == 0 || sp.Free > sp.Total {
			t.Error("SpaceOf gives no sensible figures")
		}
		v, err := volume.Containing(os.TempDir())
		t.Logf("Containing(temp): %s type=%q, err %s", mount(v), v.Type, errText(err))
		if err != nil {
			t.Error("Containing:", errText(err))
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch, err := volume.Watch(ctx, 500*time.Millisecond)
		if err != nil {
			t.Fatal("Watch:", errText(err))
		}
		n := drain(t, ch, 3*time.Second, cancel, func(e volume.Event) { t.Logf("  event %v %s", e.Kind, mount(e.Volume)) })
		t.Logf("Watch: %d event(s) in 3 s", n)
	})
}

func TestPowerRead(t *testing.T) {
	isolated(t, 2*time.Minute, func(t *testing.T) {
		st, err := power.Read(context.Background())
		if err != nil {
			t.Fatal("Read:", errText(err))
		}
		t.Logf("Read: onBattery=%v percent=%.0f powerSaver=%v batteries=%d", st.OnBattery, st.Percent, st.PowerSaver, len(st.Batteries))
		for _, b := range st.Batteries {
			t.Logf("  state=%v percent=%.0f toEmpty=%v toFull=%v", b.State, b.Percent, b.TimeToEmpty, b.TimeToFull)
			if b.Percent < 0 || b.Percent > 100 {
				t.Error("battery percent out of range")
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch, err := power.Watch(ctx, time.Second)
		if err != nil {
			t.Fatal("Watch:", errText(err))
		}
		n := drain(t, ch, 3*time.Second, cancel, func(e power.Event) { t.Logf("  event kind=%v slept=%v", e.Kind, e.Slept) })
		t.Logf("Watch: %d event(s) in 3 s", n)
	})
}

func TestIdle(t *testing.T) {
	isolated(t, 2*time.Minute, func(t *testing.T) {
		d, err := idle.Time(context.Background())
		t.Logf("Time: %v, err %s", d, errText(err))
		if err != nil || d < 0 {
			t.Error("Time failed")
		}
		time.Sleep(2 * time.Second)
		d2, err := idle.Time(context.Background())
		t.Logf("Time 2 s later: %v, err %s (grows by about 2 s while nobody touches the PC)", d2, errText(err))
		locked, err := idle.Locked(context.Background())
		t.Logf("Locked: %v, err %s", locked, errText(err))
		if err != nil {
			t.Error("Locked failed")
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch, err := idle.Watch(ctx, time.Second)
		if err != nil {
			t.Fatal("Watch:", errText(err))
		}
		n := drain(t, ch, 4*time.Second, cancel, func(e idle.Event) { t.Logf("  event idle=%v locked=%v for=%v", e.Idle, e.Locked, e.For) })
		t.Logf("Watch: %d event(s) in 4 s", n)
		if n == 0 {
			t.Error("Watch did not send the current state")
		}
	})
}

func TestNetmon(t *testing.T) {
	isolated(t, 2*time.Minute, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		st, err := netmon.Check(ctx)
		t.Logf("Check: online=%v connectivity=%v metered=%v, err %s", st.Online, st.Connectivity, st.Metered, errText(err))
		if err != nil {
			t.Error("Check:", errText(err))
		}
		m, err := netmon.New(ctx)
		if err != nil {
			t.Fatal("New:", errText(err))
		}
		s := m.Status()
		t.Logf("Monitor.Status: online=%v connectivity=%v metered=%v", s.Online, s.Connectivity, s.Metered)
		if s != st {
			t.Log("note: Check and Monitor.Status differ")
		}
		time.Sleep(2 * time.Second)
		within(t, 20*time.Second, "Monitor.Close", func() { err = m.Close() })
		t.Log("Close:", errText(err))
		if err != nil {
			t.Error("Close:", errText(err))
		}
	})
}
