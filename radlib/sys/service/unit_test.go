package service

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

func golden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs:\n--- got\n%s--- want\n%s", name, got, want)
	}
}

func fullConfig() Config {
	return Config{
		Name:         "org.example.SyncD",
		Description:  `Sync 100% of "files" \ for $USER`,
		Exec:         []string{"/opt/sync/bin/sync d", "--flag=$HOME"},
		Args:         []string{"", `a"b\c`, "%h"},
		Scope:        System,
		Start:        StartManual,
		Restart:      RestartAlways,
		RestartDelay: 1500*time.Millisecond + 1,
		Env:          []string{"A=1 2", `B="q" \ $X %i`},
		WorkingDir:   "/var/lib/sync 100%",
		Account:      "sync",
		Notify:       true,
		Listen:       []Listen{{Name: "web", Network: "tcp6", Address: ":8080"}, {Network: "unix", Address: "/run/sync.sock"}, {Network: "udp4", Address: ":53"}},
		Systemd:      []string{"WatchdogSec=30", "Nice=5"},
	}
}

func TestServiceUnitGolden(t *testing.T) {
	c := Config{Name: "org.example.Basic", Exec: []string{"/usr/bin/basic"}, RestartDelay: DefaultRestartDelay}
	golden(t, "basic.service", serviceUnit(&c, 255))
	f := fullConfig()
	if err := validate(&f, "linux"); err != nil {
		t.Fatal(err)
	}
	if err := checkUnitConfig(&f); err != nil {
		t.Fatal(err)
	}
	golden(t, "full.service", serviceUnit(&f, 255))
	golden(t, "full.socket", socketUnit(&f, true))
	both := Config{Name: "b", Exec: []string{"/b"}, Listen: []Listen{{Network: "tcp", Address: ":8080"}, {Network: "udp", Address: "[::1]:53"}}}
	golden(t, "both.socket", socketUnit(&both, false))
	for _, tt := range []struct {
		l    Listen
		want string
	}{
		{Listen{Network: "tcp6", Address: "[::]:80"}, "any6"},
		{Listen{Network: "tcp6", Address: "[0:0::0]:80"}, "any6"},
		{Listen{Network: "tcp", Address: "[::0]:80"}, "any"},
		{Listen{Network: "tcp6", Address: ":80"}, "any6"},
		{Listen{Network: "tcp", Address: "[::]:80"}, "any"},
		{Listen{Network: "udp", Address: ":80"}, "any"},
		{Listen{Network: "udp4", Address: ":80"}, "any4"},
		{Listen{Network: "tcp4", Address: "0.0.0.0:80"}, ""},
		{Listen{Network: "tcp6", Address: "[::1]:80"}, ""},
		{Listen{Network: "unix", Address: "/a:b"}, ""},
	} {
		if got := listenFamily(tt.l); got != tt.want {
			t.Errorf("listenFamily(%v) = %q, want %q", tt.l, got, tt.want)
		}
	}
}

func TestServiceUnitReload(t *testing.T) {
	const kill = `/bin/sh -c "kill -HUP $MAINPID"`
	for _, tt := range []struct {
		notify, reload bool
		version        int
		typ, exec      string
	}{
		{false, false, 255, "exec", ""},
		{true, false, 255, "notify", ""},
		{true, true, 255, "notify-reload", ""},
		{true, true, 253, "notify-reload", ""},
		{true, true, 252, "notify", kill},
		{true, true, 0, "notify", kill},
		{false, true, 255, "exec", kill},
	} {
		c := Config{Name: "x", Exec: []string{"/x"}, Notify: tt.notify, Reload: tt.reload}
		u := parseUnit(t, serviceUnit(&c, tt.version))
		got := strings.Join(u.vals["Service.ExecReload"], "|")
		if typ := u.vals["Service.Type"][0]; typ != tt.typ || got != tt.exec {
			t.Errorf("notify %v, reload %v, systemd %d: Type=%s ExecReload=%q, want %s %q", tt.notify, tt.reload, tt.version, typ, got, tt.typ, tt.exec)
		}
	}
	for s, want := range map[string]int{"255.4-1ubuntu8.18": 255, "252": 252, "259~rc1": 259, "": 0, "v255": 0, "99999999999999999999": 0} {
		if got := systemdVersion(s); got != want {
			t.Errorf("systemdVersion(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestUnitMarker(t *testing.T) {
	c := Config{Name: "x", Exec: []string{"/x"}}
	if !hasUnitMarker([]byte(serviceUnit(&c, 0))) {
		t.Error("written unit has no marker")
	}
	for _, s := range []string{"", "[Service]\n" + unitMarker + "\n", "# " + unitMarker + "\n", unitMarker + "x\n"} {
		if hasUnitMarker([]byte(s)) {
			t.Errorf("hasUnitMarker(%q) = true", s)
		}
	}
	if !hasUnitMarker([]byte("# other\n  " + unitMarker + "  \r\n[Unit]\n")) {
		t.Error("marker after a comment not found")
	}
}

func TestCheckUnitConfig(t *testing.T) {
	c := Config{Name: "x", Exec: []string{"/x"}, Args: []string{"a", ";"}}
	if err := checkUnitConfig(&c); err == nil || !strings.Contains(err.Error(), "Args[1]") {
		t.Errorf("lone ';' = %v", err)
	}
	c = Config{Name: "x", Exec: []string{"/x"}, Listen: []Listen{{Name: "a"}, {Name: "b"}}}
	if err := checkUnitConfig(&c); err == nil {
		t.Error("two Listen names accepted")
	}
	c = Config{Name: "x", Exec: []string{"/x"}, Listen: []Listen{{Network: "tcp6", Address: ":1"}, {Network: "udp", Address: "[::]:2"}}}
	if err := checkUnitConfig(&c); err == nil {
		t.Error("IPv6-only and dual-stack bare ports in one unit accepted")
	}
}

func TestUnitText(t *testing.T) {
	for in, want := range map[string]string{
		"a%b": "a%%b", `a\`: `a\\`, `a\\`: `a\\`, `a\ `: `a\\`, `a\\\`: `a\\\\`, "plain": "plain",
	} {
		if got := unitText(in); got != want {
			t.Errorf("unitText(%q) = %q, want %q", in, got, want)
		}
	}
	if got := durationMillis(1500*time.Millisecond + 1); got != "1501ms" {
		t.Errorf("durationMillis = %q", got)
	}
}

// parsedUnit is a unit file read the way systemd's parser reads it: lines
// joined at a trailing unescaped backslash, comments dropped, and each
// assignment kept with its section.
type parsedUnit struct {
	keys []string // "Section.Key", in order
	vals map[string][]string
}

func parseUnit(t *testing.T, s string) parsedUnit {
	t.Helper()
	p := parsedUnit{vals: map[string][]string{}}
	section := ""
	var cont string
	for _, raw := range strings.Split(s, "\n") {
		l := strings.TrimSpace(raw)
		if cont != "" {
			l = cont + " " + l
			cont = ""
		}
		if escaped(l) {
			cont = l[:len(l)-1]
			continue
		}
		if l == "" || l[0] == '#' || l[0] == ';' {
			continue
		}
		if l[0] == '[' {
			section = strings.Trim(l, "[]")
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			t.Fatalf("line without '=': %q", l)
		}
		key := section + "." + strings.TrimSpace(k)
		p.keys = append(p.keys, key)
		p.vals[key] = append(p.vals[key], strings.TrimSpace(v))
	}
	if cont != "" {
		t.Fatalf("unit ends in a continuation")
	}
	return p
}

// escaped reports a line ending in an unescaped backslash.
func escaped(l string) bool {
	n := len(l) - len(strings.TrimRight(l, `\`))
	return n%2 == 1
}

// splitExec splits an ExecStart value as systemd's extract_first_word
// does with EXTRACT_UNQUOTE|EXTRACT_CUNESCAPE, then undoes "%%" and "$$".
func splitExec(t *testing.T, v string) []string {
	t.Helper()
	var words []string
	i := 0
	for {
		for i < len(v) && (v[i] == ' ' || v[i] == '\t') {
			i++
		}
		if i >= len(v) {
			return words
		}
		var w strings.Builder
		quote := byte(0)
		for ; i < len(v); i++ {
			c := v[i]
			if quote == 0 && (c == ' ' || c == '\t') {
				break
			}
			switch {
			case c == '\\':
				i++
				if i >= len(v) {
					t.Fatalf("trailing backslash in %q", v)
				}
				switch v[i] {
				case '\\', '"', '\'':
					w.WriteByte(v[i])
				default:
					t.Fatalf("C escape \\%c in %q", v[i], v)
				}
			case quote == 0 && (c == '"' || c == '\''):
				quote = c
			case c == quote:
				quote = 0
			case c == '%':
				if i+1 >= len(v) || v[i+1] != '%' {
					t.Fatalf("specifier in %q", v)
				}
				i++
				w.WriteByte('%')
			case c == '$':
				if i+1 >= len(v) || v[i+1] != '$' {
					t.Fatalf("variable in %q", v)
				}
				i++
				w.WriteByte('$')
			default:
				w.WriteByte(c)
			}
		}
		if quote != 0 {
			t.Fatalf("open quote in %q", v)
		}
		words = append(words, w.String())
	}
}

func unspec(s string) string { return strings.ReplaceAll(s, "%%", "%") }

func FuzzServiceUnit(f *testing.F) {
	f.Add("desc", "arg", "V=x", "/w", "Nice=1")
	f.Add("a\\", "b\\\\", "V=\"q\\", "/w\\", "Nice=1\\")
	f.Add("%n", "$X;", "V=%i $Y", "/a b", "LimitNOFILE=1")
	f.Add("d", "a", "V=1", "", "Nice=1")
	f.Add("x\n[Service]\nExecStartPre=/bin/sh", ";", "V=\nX", "/", "A=b")
	f.Fuzz(func(t *testing.T, desc, arg, env, wd, extra string) {
		c := Config{Name: "fz", Description: desc, Exec: []string{"/bin/prog"}, Args: []string{arg},
			Env: []string{env}, WorkingDir: wd, Systemd: []string{extra}, RestartDelay: DefaultRestartDelay}
		if validate(&c, "linux") != nil || checkUnitConfig(&c) != nil {
			return
		}
		u := parseUnit(t, serviceUnit(&c, 255))
		want := []string{"Unit.Description", "Service.Type", "Service.ExecStart", "Service.Restart",
			"Service.RestartSec", "Service.WorkingDirectory", "Service.Environment", "Service." + strings.SplitN(extra, "=", 2)[0],
			"Install.WantedBy"}
		if wd == "" {
			want = slices.DeleteFunc(want, func(k string) bool { return k == "Service.WorkingDirectory" })
		}
		if strings.Join(u.keys, ",") != strings.Join(want, ",") {
			t.Fatalf("keys %v, want %v", u.keys, want)
		}
		if got := splitExec(t, u.vals["Service.ExecStart"][0]); len(got) != 2 || got[0] != "/bin/prog" || got[1] != arg {
			t.Fatalf("ExecStart words %q, want [/bin/prog %q]", got, arg)
		}
		if got := u.vals["Service.Environment"][0]; len(got) < 2 || got[0] != '"' {
			t.Fatalf("Environment %q", got)
		}
		envWords := splitExecNoDollar(t, u.vals["Service.Environment"][0])
		if len(envWords) != 1 || envWords[0] != env {
			t.Fatalf("Environment words %q, want %q", envWords, env)
		}
		if got := strings.TrimRight(unspec(u.vals["Unit.Description"][0]), `\`); got != strings.TrimRight(strings.TrimSpace(desc), `\`) && desc != "" {
			t.Fatalf("Description %q from %q", got, desc)
		}
	})
}

// splitExecNoDollar splits an Environment value: like ExecStart, but '$'
// is not special.
func splitExecNoDollar(t *testing.T, v string) []string {
	return splitExec(t, strings.ReplaceAll(v, "$", "$$"))
}

func TestValuesSystemdRefuses(t *testing.T) {
	base := func() Config { return Config{Name: "x", Exec: []string{"/opt/x/x"}} }
	for field, change := range map[string]func(*Config){
		"Exec[0]":    func(c *Config) { c.Exec[0] = "/opt/Bob's/x" },
		"WorkingDir": func(c *Config) { c.WorkingDir = "/opt/x/../y" },
	} {
		c := base()
		change(&c)
		var ce *ConfigError
		if err := checkUnitConfig(&c); !errors.As(err, &ce) || ce.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
	for _, p := range []string{`/opt/a"b/x`, `/opt/a\b/x`, "/opt/x/x/"} {
		c := base()
		c.Exec[0] = p
		if checkUnitConfig(&c) == nil {
			t.Errorf("Exec %q accepted", p)
		}
	}
	// No variable expands in the program's path; one does in an argument.
	c := base()
	c.Exec[0], c.Args = "/opt/a$b/x", []string{"x$y"}
	if u := serviceUnit(&c, 0); !strings.Contains(u, "\nExecStart=\"/opt/a$b/x\" \"x$$y\"\n") {
		t.Errorf("ExecStart in\n%s", u)
	}
}

func TestNoncharacters(t *testing.T) {
	for _, s := range []string{"x\ufffe", "x\uffff", "\ufdd0", "\ufdef", "\U0001fffe"} {
		if checkText("Description", s, 100) == nil {
			t.Errorf("%+q accepted", s)
		}
	}
	for _, s := range []string{"\ufffd", "\ufdf0", "\ufdcf"} {
		if err := checkText("Description", s, 100); err != nil {
			t.Errorf("%+q: %v", s, err)
		}
	}
}
