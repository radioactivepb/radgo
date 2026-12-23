package autolink

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var autolinkSchemes = []string{"http", "https", "ftp"}

func autolinkShow(links []Link, s string) string {
	var b strings.Builder
	for _, l := range links {
		b.WriteString("[" + s[l.Start:l.End] + "=" + l.URL + "]")
	}
	return b.String()
}

// TestBareDomainsHook checks that bare domains are linked only through
// the PublicDomain hook, and never without one or in GFM mode.
func TestBareDomainsHook(t *testing.T) {
	const s = "see example.com, README.md and www.a.org"
	var asked []string
	hook := func(host string) bool {
		asked = append(asked, host)
		return host == "example.com"
	}
	for _, c := range []struct {
		name string
		o    Options
		want string
	}{
		{"nil hook", Options{Schemes: autolinkSchemes, BareDomains: true}, "[www.a.org=https://www.a.org]"},
		{"hook", Options{Schemes: autolinkSchemes, BareDomains: true, PublicDomain: hook}, "[example.com=https://example.com][www.a.org=https://www.a.org]"},
		{"off", Options{Schemes: autolinkSchemes, PublicDomain: hook}, "[www.a.org=https://www.a.org]"},
		{"gfm", Options{GFM: true, Schemes: autolinkSchemes, BareDomains: true, PublicDomain: hook}, "[www.a.org=http://www.a.org]"},
	} {
		asked = nil
		if got := autolinkShow(Find(s, c.o), s); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
		if c.name != "hook" && len(asked) > 0 {
			t.Errorf("%s: hook called for %q", c.name, asked)
		}
	}
}

// TestMarkdownSkipsPSL checks with go list -deps that doc/markdown links
// neither net/psl nor text/linkify, the point of this package (#537).
func TestMarkdownSkipsPSL(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(gobin, "list", "-deps", "./doc/markdown")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, p := range strings.Fields(string(out)) {
		if strings.HasSuffix(p, "/net/psl") || strings.HasSuffix(p, "/text/linkify") || strings.HasSuffix(p, "/idna") {
			t.Errorf("doc/markdown depends on %s", p)
		}
	}
	if !strings.Contains(string(out), "/internal/autolink") {
		t.Error("doc/markdown does not use internal/autolink")
	}
}
