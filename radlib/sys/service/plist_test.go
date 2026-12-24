package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/plist"
)

func TestJobGolden(t *testing.T) {
	c := Config{Name: "org.example.Basic", Exec: []string{"/usr/local/bin/basic"}, RestartDelay: DefaultRestartDelay}
	b, err := marshalJob(&c, "/Users/u")
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "basic.plist", string(b))
	f := fullConfig()
	f.Listen = nil
	f.Start = StartAuto
	f.Restart = RestartOnFailure
	f.Launchd = map[string]any{"Nice": 5, "ProcessType": "Background"}
	f.LogPath = "/var/log/sync.log"
	if err := validate(&f, "darwin"); err != nil {
		t.Fatal(err)
	}
	b, err = marshalJob(&f, "/Users/u")
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "full.plist", string(b))
	if !hasPlistMarker(b) {
		t.Error("no marker")
	}
	// It reads back as a plist with the fields set.
	var job map[string]any
	if _, err := plist.Unmarshal(b, &job); err != nil {
		t.Fatal(err)
	}
	if job["Label"] != f.Name || job["UserName"] != "sync" || job["RunAtLoad"] != true {
		t.Errorf("job %v", job)
	}
}

func TestPlistReload(t *testing.T) {
	for _, reload := range []bool{false, true} {
		// A description or argument that holds the marker is not one: it
		// comes after the <plist> element.
		c := Config{Name: "x", Exec: []string{"/x", plistReloadMarker}, Reload: reload}
		b, err := marshalJob(&c, "/Users/u")
		if err != nil {
			t.Fatal(err)
		}
		if !hasPlistMarker(b) || hasPlistReload(b) != reload {
			t.Errorf("Reload %v: markers %v, %v in\n%s", reload, hasPlistMarker(b), hasPlistReload(b), b)
		}
		var job map[string]any
		if _, err := plist.Unmarshal(b, &job); err != nil {
			t.Errorf("Reload %v: %v", reload, err)
		}
	}
	if hasPlistReload([]byte(plistReloadMarker + "\n<plist></plist>")) {
		t.Error("a plist of another program takes reloads")
	}
}

func TestJobRestartAndStart(t *testing.T) {
	for _, tt := range []struct {
		start   StartMode
		restart Restart
		keep    any
	}{
		{StartAuto, RestartAlways, true},
		{StartAuto, RestartOnFailure, map[string]any{"SuccessfulExit": false}},
		{StartAuto, RestartNever, nil},
		{StartManual, RestartAlways, nil},
	} {
		c := Config{Name: "x", Exec: []string{"/x"}, Start: tt.start, Restart: tt.restart, RestartDelay: 1500 * time.Millisecond}
		job, err := launchdJob(&c, "/Users/u")
		if err != nil {
			t.Fatal(err)
		}
		if got := job["KeepAlive"]; !equalAny(got, tt.keep) {
			t.Errorf("%v %v: KeepAlive %v, want %v", tt.start, tt.restart, got, tt.keep)
		}
		if job["RunAtLoad"] != (tt.start == StartAuto) || job["ThrottleInterval"] != int64(2) {
			t.Errorf("job %v", job)
		}
		if job["StandardOutPath"] != "/Users/u/Library/Logs/x.log" {
			t.Errorf("log path %v", job["StandardOutPath"])
		}
	}
	c := Config{Name: "x", Exec: []string{"/x"}, Scope: System}
	job, _ := launchdJob(&c, "/var/root")
	if job["StandardErrorPath"] != "/Library/Logs/x.log" {
		t.Errorf("system log path %v", job["StandardErrorPath"])
	}
}

func equalAny(a, b any) bool {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		return len(am) == len(bm) && am["SuccessfulExit"] == bm["SuccessfulExit"]
	}
	return a == b
}

func TestLaunchdValues(t *testing.T) {
	c := Config{Name: "x", Exec: []string{"/x"}, Launchd: map[string]any{"Sockets": map[string]any{"a": []any{"ok", "bad\nline"}}}}
	if _, err := launchdJob(&c, "/"); err == nil {
		t.Error("control character in a Launchd value accepted")
	}
	c.Launchd = map[string]any{"Data": []byte{0, 1}, "N": nil, "P": new(int)}
	if _, err := launchdJob(&c, "/"); err != nil {
		t.Errorf("plain Launchd values refused: %v", err)
	}
}

func TestPlistMarker(t *testing.T) {
	for _, s := range []string{"", "<plist>" + plistMarker, "<?xml?>\n<plist/>"} {
		if hasPlistMarker([]byte(s)) {
			t.Errorf("hasPlistMarker(%q) = true", s)
		}
	}
	if strings.Contains(plistMarker[4:len(plistMarker)-3], "--") {
		t.Error("marker comment holds --")
	}
}

func TestBundleIDFor(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "Sync.app", "Contents")
	os.MkdirAll(filepath.Join(app, "MacOS"), 0o755)
	info, _ := plist.Marshal(map[string]any{"CFBundleIdentifier": "org.example.Sync"}, plist.XML)
	os.WriteFile(filepath.Join(app, "Info.plist"), info, 0o644)
	// bundleIDFor takes a macOS path, with slashes.
	syncd := filepath.ToSlash(filepath.Join(app, "MacOS", "syncd"))
	if got := bundleIDFor(syncd); got != "org.example.Sync" {
		t.Errorf("bundleIDFor = %q", got)
	}
	if got := bundleIDFor("/usr/local/bin/syncd"); got != "" {
		t.Errorf("bundleIDFor outside an app = %q", got)
	}
	os.WriteFile(filepath.Join(app, "Info.plist"), []byte("not a plist"), 0o644)
	if got := bundleIDFor(syncd); got != "" {
		t.Errorf("bundleIDFor with a bad Info.plist = %q", got)
	}
}

func TestLaunchdExit(t *testing.T) {
	for st, want := range map[int]int{0: 0, 256: 1, 768: 3, 9: 137, 15: 143} {
		if got := launchdExit(st); got != want {
			t.Errorf("launchdExit(%d) = %d, want %d", st, got, want)
		}
	}
}

func TestLaunchdSockets(t *testing.T) {
	c := Config{Name: "org.example.S", Exec: []string{"/usr/local/bin/s"}, Env: []string{"A=1"}, RestartDelay: DefaultRestartDelay,
		Listen: []Listen{
			{Network: "tcp", Address: ":8080"},
			{Network: "tcp4", Address: ":8081"},
			{Network: "udp", Address: "[::1]:53"},
			{Name: "ctl", Network: "unix", Address: "/tmp/s.sock"},
		}}
	if err := validate(&c, "darwin"); err != nil {
		t.Fatal(err)
	}
	b, err := marshalJob(&c, "/Users/u")
	if err != nil {
		t.Fatal(err)
	}
	var job struct {
		Env     map[string]string           `plist:"EnvironmentVariables"`
		Sockets map[string][]map[string]any `plist:"Sockets"`
	}
	if _, err := plist.Unmarshal(b, &job); err != nil {
		t.Fatal(err)
	}
	if job.Env[launchdSocketsEnv] != "org.example.S:ctl" || job.Env["A"] != "1" {
		t.Errorf("env %v", job.Env)
	}
	got := fmt.Sprint(job.Sockets)
	want := "map[ctl:[map[SockFamily:Unix SockPathMode:438 SockPathName:/tmp/s.sock SockType:stream]] " +
		"org.example.S:[map[SockServiceName:8080 SockType:stream] map[SockFamily:IPv4 SockServiceName:8081 SockType:stream] " +
		"map[SockFamily:IPv6 SockNodeName:::1 SockServiceName:53 SockType:dgram]]]"
	if got != want {
		t.Errorf("sockets\n%s\nwant\n%s", got, want)
	}
}

func TestLaunchdListenChecks(t *testing.T) {
	base := func() Config {
		return Config{Name: "x", Exec: []string{"/x"}, Listen: []Listen{{Network: "tcp", Address: ":1"}}}
	}
	for field, change := range map[string]func(*Config){
		"Listen[0].Address": func(c *Config) { c.Listen[0] = Listen{Network: "unix", Address: "@abstract"} },
		"Listen[1].Address": func(c *Config) {
			c.Listen = append(c.Listen, Listen{Network: "unix", Address: "/" + strings.Repeat("a", 103)})
		},
		"Env[0]":             func(c *Config) { c.Env = []string{launchdSocketsEnv + "=x"} },
		`Launchd["Sockets"]`: func(c *Config) { c.Launchd = map[string]any{"Sockets": map[string]any{}} },
	} {
		c := base()
		change(&c)
		var ce *ConfigError
		if err := validate(&c, "darwin"); !errors.As(err, &ce) || ce.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
	// A caller's own Sockets key stays allowed without Listen.
	c := base()
	c.Listen, c.Launchd = nil, map[string]any{"Sockets": map[string]any{}}
	if err := validate(&c, "darwin"); err != nil {
		t.Errorf("Launchd Sockets without Listen: %v", err)
	}
}

func TestLoadsAtInstall(t *testing.T) {
	tcp, unix := Listen{Network: "tcp", Address: ":1"}, Listen{Network: "unix", Address: "/tmp/a"}
	for _, c := range []struct {
		start  StartMode
		listen []Listen
		want   bool
	}{
		{StartManual, []Listen{tcp}, true},
		{StartAuto, []Listen{tcp}, false},
		{StartManual, []Listen{tcp, unix}, false},
		{StartManual, []Listen{{Network: "unixgram", Address: "/tmp/a"}}, false},
		{StartManual, nil, false},
	} {
		if got := loadsAtInstall(&Config{Start: c.start, Listen: c.listen}); got != c.want {
			t.Errorf("%v %v: %v", c.start, c.listen, got)
		}
	}
}
