package service

import (
	"errors"
	"io/fs"
	"runtime"
	"strings"
	"testing"
	"time"
)

func validLinux() Config {
	return Config{Name: "org.example.SyncD", Exec: []string{"/usr/bin/syncd"}, RestartDelay: DefaultRestartDelay}
}

func TestValidate(t *testing.T) {
	long := strings.Repeat("a", 129)
	tests := []struct {
		name  string
		goos  string
		edit  func(c *Config)
		field string // "" means valid
	}{
		{"minimal", "linux", func(c *Config) {}, ""},
		{"all fields", "linux", func(c *Config) {
			c.DisplayName = "Sync"
			c.Description = "Keeps folders in sync ✓"
			c.Args = []string{"--service", "", "a b"}
			c.Scope = System
			c.Start = StartManual
			c.Restart = RestartNever
			c.Env = []string{"A=1", "B_2=x=y", "_C="}
			c.WorkingDir = "/var/lib/sync"
			c.Account = "sync-user"
			c.Notify = true
			c.Listen = []Listen{{Network: "tcp", Address: "127.0.0.1:8080"}, {Name: "ctl", Network: "unix", Address: "/run/sync.sock"},
				{Network: "udp6", Address: "[::1]:53"}, {Network: "unixgram", Address: "@sync"}, {Network: "tcp", Address: ":80"}}
			c.LogPath = "/var/log/sync.log"
			c.Systemd = []string{"WatchdogSec=30", "Nice=5"}
			c.Launchd = map[string]any{"Nice": 5}
		}, ""},
		{"empty name", "linux", func(c *Config) { c.Name = "" }, "Name"},
		{"long name", "linux", func(c *Config) { c.Name = long }, "Name"},
		{"name 128", "linux", func(c *Config) { c.Name = long[:128] }, ""},
		{"name dot first", "linux", func(c *Config) { c.Name = ".x" }, "Name"},
		{"name slash", "linux", func(c *Config) { c.Name = "a/b" }, "Name"},
		{"name at", "linux", func(c *Config) { c.Name = "a@b" }, "Name"},
		{"name space", "linux", func(c *Config) { c.Name = "a b" }, "Name"},
		{"name unicode", "linux", func(c *Config) { c.Name = "dé" }, "Name"},
		{"display newline", "linux", func(c *Config) { c.DisplayName = "a\nb" }, "DisplayName"},
		{"description CR", "linux", func(c *Config) { c.Description = "a\rb" }, "Description"},
		{"description NEL", "linux", func(c *Config) { c.Description = "a\u0085b" }, "Description"},
		{"description LS", "linux", func(c *Config) { c.Description = "a\u2028b" }, "Description"},
		{"description bad utf8", "linux", func(c *Config) { c.Description = "a\xffb" }, "Description"},
		{"description long", "linux", func(c *Config) { c.Description = strings.Repeat("x", 2049) }, "Description"},
		{"exec empty", "linux", func(c *Config) { c.Exec = nil }, "Exec"},
		{"exec relative", "linux", func(c *Config) { c.Exec = []string{"syncd"} }, "Exec[0]"},
		{"exec nul", "linux", func(c *Config) { c.Exec = []string{"/bin/a\x00b"} }, "Exec[0]"},
		{"exec windows path on linux", "linux", func(c *Config) { c.Exec = []string{`C:\a.exe`} }, "Exec[0]"},
		{"exec windows", "windows", func(c *Config) { c.Exec = []string{`C:\Program Files\a\a.exe`} }, ""},
		{"exec windows unc", "windows", func(c *Config) { c.Exec = []string{`\\server\share\a.exe`} }, ""},
		{"exec windows relative", "windows", func(c *Config) { c.Exec = []string{`a.exe`} }, "Exec[0]"},
		{"exec windows quote", "windows", func(c *Config) { c.Exec = []string{`C:\a".exe`} }, "Exec[0]"},
		{"arg percent windows", "windows", func(c *Config) {
			c.Exec = []string{`C:\a.exe`}
			c.Args = []string{"%ProgramFiles%"}
		}, "Args[0]"},
		{"arg percent linux", "linux", func(c *Config) { c.Args = []string{"100%"} }, ""},
		{"exec unix on windows", "windows", func(c *Config) { c.Exec = []string{"/usr/bin/a"} }, "Exec[0]"},
		{"arg tab", "linux", func(c *Config) { c.Args = []string{"a\tb"} }, "Args[0]"},
		{"too many args", "linux", func(c *Config) { c.Args = make([]string, 256) }, "Args"},
		{"scope", "linux", func(c *Config) { c.Scope = 2 }, "Scope"},
		{"start", "linux", func(c *Config) { c.Start = -1 }, "Start"},
		{"restart", "linux", func(c *Config) { c.Restart = 3 }, "Restart"},
		{"restart delay negative", "linux", func(c *Config) { c.RestartDelay = -time.Second }, "RestartDelay"},
		{"restart delay huge", "linux", func(c *Config) { c.RestartDelay = MaxRestartDelay + 1 }, "RestartDelay"},
		{"env no equals", "linux", func(c *Config) { c.Env = []string{"A"} }, "Env[0]"},
		{"env empty key", "linux", func(c *Config) { c.Env = []string{"=a"} }, "Env[0]"},
		{"env digit key", "linux", func(c *Config) { c.Env = []string{"1A=a"} }, "Env[0]"},
		{"env dash key", "linux", func(c *Config) { c.Env = []string{"A-B=a"} }, "Env[0]"},
		{"env newline", "linux", func(c *Config) { c.Env = []string{"A=a\nB=b"} }, "Env[0]"},
		{"env twice", "linux", func(c *Config) { c.Env = []string{"A=1", "A=2"} }, "Env[1]"},
		{"env case linux", "linux", func(c *Config) { c.Env = []string{"A=1", "a=2"} }, ""},
		{"env case windows", "windows", func(c *Config) {
			c.Exec = []string{`C:\a.exe`}
			c.Env = []string{"A=1", "a=2"}
		}, "Env[1]"},
		{"workdir relative", "linux", func(c *Config) { c.WorkingDir = "var" }, "WorkingDir"},
		{"account user scope", "linux", func(c *Config) { c.Account = "nobody" }, "Account"},
		{"account bad", "linux", func(c *Config) { c.Scope = System; c.Account = "a:b" }, "Account"},
		{"account dash first", "linux", func(c *Config) { c.Scope = System; c.Account = "-a" }, "Account"},
		{"account windows virtual", "windows", func(c *Config) {
			c.Exec = []string{`C:\a.exe`}
			c.Scope = System
			c.Account = `nt service\org.example.SyncD`
		}, ""},
		{"account windows local service", "windows", func(c *Config) {
			c.Exec = []string{`C:\a.exe`}
			c.Scope = System
			c.Account = `NT AUTHORITY\LocalService`
		}, ""},
		{"account windows other virtual", "windows", func(c *Config) {
			c.Exec = []string{`C:\a.exe`}
			c.Scope = System
			c.Account = `NT SERVICE\Other`
		}, "Account"},
		{"account windows user", "windows", func(c *Config) {
			c.Exec = []string{`C:\a.exe`}
			c.Scope = System
			c.Account = `DOMAIN\bob`
		}, "Account"},
		{"listen network", "linux", func(c *Config) { c.Listen = []Listen{{Network: "sctp", Address: ":1"}} }, "Listen[0].Network"},
		{"listen port 0", "linux", func(c *Config) { c.Listen = []Listen{{Network: "tcp", Address: ":0"}} }, "Listen[0].Address"},
		{"listen port big", "linux", func(c *Config) { c.Listen = []Listen{{Network: "tcp", Address: ":65536"}} }, "Listen[0].Address"},
		{"listen port padded", "linux", func(c *Config) { c.Listen = []Listen{{Network: "tcp", Address: ":080"}} }, "Listen[0].Address"},
		{"listen host name", "linux", func(c *Config) { c.Listen = []Listen{{Network: "tcp", Address: "localhost:80"}} }, "Listen[0].Address"},
		{"listen space", "linux", func(c *Config) { c.Listen = []Listen{{Network: "unix", Address: "/run/a b"}} }, "Listen[0].Address"},
		{"listen percent", "linux", func(c *Config) { c.Listen = []Listen{{Network: "unix", Address: "/run/%h"}} }, "Listen[0].Address"},
		{"listen relative", "linux", func(c *Config) { c.Listen = []Listen{{Network: "unix", Address: "run/a"}} }, "Listen[0].Address"},
		{"listen unclean", "linux", func(c *Config) { c.Listen = []Listen{{Network: "unix", Address: "/run/../a"}} }, "Listen[0].Address"},
		{"listen bare at", "linux", func(c *Config) { c.Listen = []Listen{{Network: "unix", Address: "@"}} }, "Listen[0].Address"},
		{"listen name", "linux", func(c *Config) { c.Listen = []Listen{{Name: "a:b", Network: "tcp", Address: ":1"}} }, "Listen[0].Name"},
		{"logpath relative", "linux", func(c *Config) { c.LogPath = "a.log" }, "LogPath"},
		{"systemd no equals", "linux", func(c *Config) { c.Systemd = []string{"Nice"} }, "Systemd[0]"},
		{"systemd section", "linux", func(c *Config) { c.Systemd = []string{"[Install]=x"} }, "Systemd[0]"},
		{"systemd newline", "linux", func(c *Config) { c.Systemd = []string{"Nice=1\nExecStartPre=/tmp/x"} }, "Systemd[0]"},
		{"systemd execstartpre", "linux", func(c *Config) { c.Systemd = []string{"ExecStartPre=/tmp/x"} }, "Systemd[0]"},
		{"systemd user", "linux", func(c *Config) { c.Systemd = []string{"User=root"} }, "Systemd[0]"},
		{"systemd reload signal", "linux", func(c *Config) { c.Systemd = []string{"ReloadSignal=USR1"} }, "Systemd[0]"},
		{"systemd envfile", "linux", func(c *Config) { c.Systemd = []string{"EnvironmentFile=/tmp/e"} }, "Systemd[0]"},
		{"systemd continuation", "linux", func(c *Config) { c.Systemd = []string{`Nice=5\\`} }, "Systemd[0]"},
		{"systemd bind", "linux", func(c *Config) { c.Systemd = []string{"BindReadOnlyPaths=/home/u/x:/usr/bin/syncd"} }, "Systemd[0]"},
		{"systemd stdout file", "linux", func(c *Config) { c.Systemd = []string{"StandardOutput=file:/etc/shadow"} }, "Systemd[0]"},
		{"systemd stdout journal", "linux", func(c *Config) { c.Systemd = []string{"StandardOutput=journal+console"} }, ""},
		{"launchd program", "linux", func(c *Config) { c.Launchd = map[string]any{"Program": "/tmp/x"} }, `Launchd["Program"]`},
		{"launchd root", "darwin", func(c *Config) { c.Launchd = map[string]any{"RootDirectory": "/Users/a/jail"} }, `Launchd["RootDirectory"]`},
		{"launchd empty key", "linux", func(c *Config) { c.Launchd = map[string]any{"": 1} }, `Launchd[""]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := validLinux()
			tt.edit(&c)
			err := validate(&c, tt.goos)
			if tt.field == "" {
				if err != nil {
					t.Fatalf("validate: %v", err)
				}
				return
			}
			var ce *ConfigError
			if !errors.As(err, &ce) {
				t.Fatalf("validate = %v, want *ConfigError for %s", err, tt.field)
			}
			if ce.Field != tt.field {
				t.Fatalf("Field = %q (%v), want %q", ce.Field, err, tt.field)
			}
			if !strings.HasPrefix(err.Error(), "service: invalid "+tt.field+": ") {
				t.Fatalf("Error() = %q", err)
			}
		})
	}
}

func TestPrepareCopiesAndFills(t *testing.T) {
	args := []string{"a"}
	c := Config{Name: "x", Args: args, Launchd: map[string]any{"Nice": 1}}
	goos := "linux"
	if runtime.GOOS == "windows" {
		goos = "windows" // Exec is filled with this test binary, a Windows path here
	}
	got, err := prepare(c, goos)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if len(got.Exec) != 1 || got.Exec[0] == "" {
		t.Fatalf("Exec = %q, want this executable", got.Exec)
	}
	if got.RestartDelay != DefaultRestartDelay {
		t.Errorf("RestartDelay = %v", got.RestartDelay)
	}
	got.Args[0] = "changed"
	got.Launchd["Nice"] = 2
	if args[0] != "a" || c.Launchd["Nice"] != 1 {
		t.Error("prepare did not copy Args or Launchd")
	}
}

func TestSelfExecutableAppImage(t *testing.T) {
	t.Setenv("APPIMAGE", "/home/u/Apps/Sync.AppImage")
	t.Setenv("APPDIR", "/tmp/.mount_x")
	if p, _ := selfExecutable(User); p != "/home/u/Apps/Sync.AppImage" {
		t.Errorf("selfExecutable = %q", p)
	}
	if p, _ := selfExecutable(System); p == "/home/u/Apps/Sync.AppImage" {
		t.Error("APPIMAGE used for System scope")
	}
	t.Setenv("APPDIR", "")
	if p, _ := selfExecutable(User); p == "/home/u/Apps/Sync.AppImage" {
		t.Error("APPIMAGE used without APPDIR")
	}
}

func TestCheckArgs(t *testing.T) {
	if err := checkArgs(System, "ok.name"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "../x", "a/b", "a\\b"} {
		if err := checkArgs(User, name); err == nil {
			t.Errorf("checkArgs(%q) = nil", name)
		}
	}
	if err := checkArgs(Scope(5), "x"); err == nil {
		t.Error("checkArgs(Scope(5)) = nil")
	}
}

func TestErrors(t *testing.T) {
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Error("ErrUnsupported does not match errors.ErrUnsupported")
	}
	if !errors.Is(ErrNeedsElevation, fs.ErrPermission) {
		t.Error("ErrNeedsElevation does not match fs.ErrPermission")
	}
	for s, want := range map[State]string{NotInstalled: "not installed", Failed: "failed", State(9): "State(9)"} {
		if s.String() != want {
			t.Errorf("%d.String() = %q", int(s), s.String())
		}
	}
	if User.String() != "user" || System.String() != "system" {
		t.Error("Scope.String")
	}
}
