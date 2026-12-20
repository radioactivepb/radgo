package ssh

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const configTestFile = `
# global defaults come last in practice, but lines before any Host apply to all
IdentityFile ~/.ssh/id_global

Host db prod-*  !prod-legacy
    HostName %h.corp.example
    User=dba
    Port 2222
    IdentityFile "~/.ssh/keys/%r at %h"
    ProxyJump bastion

Host bastion
    HostName bastion.corp.example
    User jump

Match host foo
    User ignored

Host *
    User fallback
    Port 22
    ProxyJump none
    ServerAliveInterval 30
`

func TestConfigLookup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	c, err := ParseConfig(strings.NewReader(configTestFile))
	if err != nil {
		t.Fatal(err)
	}
	h := c.Lookup("DB")
	want := HostConfig{Host: "DB", HostName: "DB.corp.example", User: "dba", Port: 2222, ProxyJump: "bastion",
		IdentityFiles: []string{home + "/.ssh/id_global", home + "/.ssh/keys/dba at DB.corp.example"}}
	if h.Host != want.Host || h.HostName != want.HostName || h.User != want.User || h.Port != want.Port ||
		h.ProxyJump != want.ProxyJump || !slices.Equal(h.IdentityFiles, want.IdentityFiles) {
		t.Fatalf("db:\n got %+v\nwant %+v", h, want)
	}
	if h.Addr() != "DB.corp.example:2222" {
		t.Errorf("Addr %q", h.Addr())
	}
	if h := c.Lookup("prod-legacy"); h.User != "fallback" || h.ProxyJump != "" || h.HostName != "prod-legacy" || h.Port != 22 {
		t.Errorf("negated pattern: %+v", h)
	}
	if h := c.Lookup("prod-web1"); h.User != "dba" {
		t.Errorf("wildcard: %+v", h)
	}
	if h := c.Lookup("foo"); h.User != "fallback" {
		t.Errorf("Match block applied: %+v", h)
	}
	var nilConf *Config
	if h := nilConf.Lookup("x"); h.HostName != "x" || h.Port != 22 || h.User != "" {
		t.Errorf("nil config: %+v", h)
	}
}

func TestConfigErrors(t *testing.T) {
	for _, in := range []string{
		"Host\n",
		"Port abc\n",
		"Port 70000\n",
		"User a b\n",
		`HostName "unterminated` + "\n",
		strings.Repeat("#", maxConfigSize+10),
	} {
		if _, err := ParseConfig(strings.NewReader(in)); err == nil {
			t.Errorf("accepted %.40q", in)
		}
	}
}

func TestConfigInclude(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	os.MkdirAll(filepath.Join(dir, "conf.d"), 0o700)
	os.WriteFile(filepath.Join(dir, "config"), []byte("Include conf.d/*.conf missing.conf\nHost *\n  User last\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "conf.d", "a.conf"), []byte("Host a\n  HostName a.example\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "conf.d", "b.conf"), []byte("Host b\n  User bee\n"), 0o600)
	c, err := LoadConfig(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	if h := c.Lookup("a"); h.HostName != "a.example" || h.User != "last" {
		t.Errorf("a: %+v", h)
	}
	if h := c.Lookup("b"); h.User != "bee" {
		t.Errorf("b: %+v", h)
	}
	// An Include loop stops at the depth bound.
	os.WriteFile(filepath.Join(dir, "loop"), []byte("Include loop\n"), 0o600)
	if _, err := LoadConfig(filepath.Join(dir, "loop")); err == nil {
		t.Error("Include loop accepted")
	}
	if _, err := LoadConfig(filepath.Join(dir, "absent")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}

// TestConfigIncludeScope checks that Include follows OpenSSH scoping:
// included lines apply only where the enclosing block does, and the
// enclosing block goes on after the Include.
func TestConfigIncludeScope(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	load := func(name string) *Config {
		t.Helper()
		c, err := LoadConfig(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// (a) A top-level line after a top-level Include applies to every
	// host, not just to the included file's last Host.
	write("inc", "Host special\n  HostName special.example\n")
	write("top", "Include inc\nUser globaluser\n")
	c := load("top")
	for _, host := range []string{"special", "plain"} {
		if h := c.Lookup(host); h.User != "globaluser" {
			t.Errorf("top-level after Include, %s: %+v", host, h)
		}
	}
	if h := c.Lookup("special"); h.HostName != "special.example" {
		t.Errorf("included Host: %+v", h)
	}

	// (b) An Include inside "Host other" applies only to other, even
	// for the included file's "Host *" and its lines before any Host.
	write("leak", "Port 2200\nHost *\n  HostName leaked\n")
	write("scoped", "Host other\n  Include leak\n  User otheruser\nHost *\n  User everyone\n")
	c = load("scoped")
	if h := c.Lookup("plain"); h.HostName != "plain" || h.Port != 22 || h.User != "everyone" {
		t.Errorf("Include in Host other leaked to plain: %+v", h)
	}
	if h := c.Lookup("other"); h.HostName != "leaked" || h.Port != 2200 || h.User != "otheruser" {
		t.Errorf("Include in Host other, other: %+v", h)
	}

	// Nested: each level ANDs its block, and each returns to its own
	// enclosing block afterwards.
	write("n2", "Host *.corp\n  HostName deep\n")
	write("n1", "Host a*\n  Include n2\n  User a-user\nHost b*\n  User b-user\n")
	write("n0", "Host *corp\n  Include n1\n  Port 2022\nHost *\n  User nobody\n")
	c = load("n0")
	for _, tc := range []struct {
		host, hostName, user string
		port                 int
	}{
		{"a.corp", "deep", "a-user", 2022},
		{"b.corp", "b.corp", "b-user", 2022},
		{"a.home", "a.home", "nobody", 22},
		{"xcorp", "xcorp", "nobody", 2022},
	} {
		if h := c.Lookup(tc.host); h.HostName != tc.hostName || h.User != tc.user || h.Port != tc.port {
			t.Errorf("nested %s: got %s %s %d, want %s %s %d", tc.host, h.HostName, h.User, h.Port, tc.hostName, tc.user, tc.port)
		}
	}

	// An Include inside a Match block never applies.
	write("m", "Match host x\n  Include leak\nUser after\n")
	if h := load("m").Lookup("x"); h.HostName != "x" || h.Port != 22 || h.User != "" {
		t.Errorf("Include in Match applied: %+v", h)
	}
}

func TestLookupJumpIPv6(t *testing.T) {
	for spec, want := range map[string]string{
		"[::1]":           "[::1]:22",
		"u@[::1]":         "[::1]:22",
		"[::1]:2222":      "[::1]:2222",
		"ssh://[fe80::1]": "[fe80::1]:22",
	} {
		h, err := lookupJump(nil, spec)
		if err != nil || h.Addr() != want {
			t.Errorf("%s: %v %v, want %s", spec, h.Addr(), err, want)
		}
	}
	for _, spec := range []string{"[]", "[::1", "u@"} {
		if _, err := lookupJump(nil, spec); err == nil {
			t.Errorf("%s accepted", spec)
		}
	}
}

func TestConfigDialHost(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no TCP loopback: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			inner := func(c net.Conn) {
				fwdStartServer(t, c, map[string]func(net.Conn){"db:5432": fwdEcho})
			}
			fwdStartServer(t, conn, map[string]func(net.Conn){"app.internal:22": inner, "hop2.internal:22": inner})
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	conf, err := ParseConfig(strings.NewReader(`
Host app
  HostName app.internal
  ProxyJump jumper
Host jumper
  HostName 127.0.0.1
  Port ` + port + `
  User jumpuser
Host loop1
  ProxyJump loop2
Host loop2
  ProxyJump loop1
`))
	if err != nil {
		t.Fatal(err)
	}
	var hops []string
	cfgFor := func(h HostConfig) (*ClientConfig, error) {
		hops = append(hops, h.User+"@"+h.Addr())
		cfg := fwdTestConfig()
		cfg.User = h.User
		return cfg, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), stuck)
	defer cancel()
	c, err := DialHost(ctx, conf, "app", cfgFor)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"@app.internal:22", "jumpuser@127.0.0.1:" + port}; !slices.Equal(hops, want) {
		t.Errorf("hops %q, want %q", hops, want)
	}
	conn, err := c.Dial(ctx, "tcp", "db:5432")
	if err != nil {
		t.Fatal(err)
	}
	conn.Write([]byte("x"))
	if _, err := conn.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if len(c.closers) != 1 {
		t.Fatalf("closers %d", len(c.closers))
	}
	if _, err := c.closers[0].(*Client).Dial(ctx, "tcp", "app.internal:22"); err == nil {
		t.Error("jump host still open after Close")
	}

	// Two jumps on one line, the second given with user and port.
	hops = nil
	// hop2's own ProxyJump is ignored: only the first jump host's is
	// followed, as in OpenSSH.
	conf2, _ := ParseConfig(strings.NewReader("Host app2\n  HostName nothere\n  Port 1\n  ProxyJump 127.0.0.1:" + port + ",ssh://me@hop2.internal:22\n" +
		"Host hop2.internal\n  ProxyJump elsewhere.invalid:1\n"))
	c2, err := DialHost(ctx, conf2, "app2", cfgFor)
	if err == nil {
		c2.Close()
	}
	// nothere:1 does not exist behind hop2, so the last dial fails; the
	// hops before it must have been taken in order.
	if err == nil {
		t.Error("dial to nothere:1 worked")
	}
	if want := []string{"@nothere:1", "@127.0.0.1:" + port, "me@hop2.internal:22"}; !slices.Equal(hops, want) {
		t.Errorf("hops %q, want %q", hops, want)
	}

	if _, err := DialHost(ctx, conf, "loop1", cfgFor); err == nil || !strings.Contains(err.Error(), "jump hosts") {
		t.Errorf("ProxyJump loop: %v", err)
	}
	if _, err := DialHost(ctx, conf, "app", nil); err == nil {
		t.Error("nil clientConfig accepted")
	}
}

func FuzzConfigParse(f *testing.F) {
	f.Add(configTestFile)
	f.Add("Host=\"a b\" !c\nPort=22\nIdentityFile %d/%h/%p/%r/%%\n")
	f.Fuzz(func(t *testing.T, s string) {
		c, err := ParseConfig(strings.NewReader(s))
		if err != nil {
			return
		}
		for _, h := range []string{"a", "db", "prod-x", ""} {
			if hc := c.Lookup(h); hc.Port < 1 || hc.Port > 65535 {
				t.Fatalf("port %d", hc.Port)
			}
		}
	})
}
