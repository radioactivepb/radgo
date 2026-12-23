//go:build unix && !darwin

package assoc

import (
	"context"
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mimeappsHome points every folder at a temporary home and returns the
// path of its mimeapps.list.
func mimeappsHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "share"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_DIRS", filepath.Join(home, "sys-share"))
	t.Setenv("PATH", t.TempDir())
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(home, "config", "mimeapps.list")
}

var mimeappsApp = App{ID: "org.example.Pad", Name: "Pad", Exec: []string{"/bin/true"}}

var mimeappsTypes = Types{Schemes: []string{"pad"}, Files: []FileType{{MIME: "application/x-pad"}, {MIME: "text/plain"}}}

// A registration followed by its removal leaves the user's file as it
// was, byte for byte (#177).
func TestMimeappsRoundTrip(t *testing.T) {
	for name, before := range map[string]string{
		"empty":                   "",
		"one newline":             "\n",
		"comments":                "# mine\n\n[Default Applications]\n# keep\nimage/png=a.desktop\n\n\n# trailing\n",
		"no semicolon":            "[Default Applications]\ntext/plain=ed.desktop\nimage/png=a.desktop\n\n[Added Associations]\ntext/plain=ed.desktop;vi.desktop\n",
		"no final newline":        "[Default Applications]\nimage/png=a.desktop",
		"no newline, same key":    "[Default Applications]\ntext/plain=ed.desktop\n[Added Associations]\ntext/plain=ed.desktop",
		"no newline, other group": "[Other]\nk=v",
		"comment last":            "[Default Applications]\nimage/png=a.desktop\n# end",
		"bare header":             "[Default Applications]",
		"CRLF":                    "[Default Applications]\r\ntext/plain=ed.desktop\r\n\r\n[Added Associations]\r\nimage/png=a.desktop\r\n",
		"CRLF no newline":         "[Other]\r\nk=v",
		"BOM":                     "\ufeff[Default Applications]\ntext/plain=ed.desktop\n",
		"spaces":                  "  [Default Applications]  \ntext/plain =  ed.desktop ; \n\tother = x\n",
		"other groups":            "[X-Mine]\nweird line without equals\nk = a\\qb\n[Removed Associations]\ntext/plain=b.desktop\n",
		"empty groups":            "[Default Applications]\n\n[Added Associations]\n",
		"blank at end":            "[X]\nk=v\n\n",
		"duplicates":              "[Default Applications]\ntext/plain=a.desktop\ntext/plain=b.desktop\n[Default Applications]\ntext/plain=c.desktop\n",
		"empty value":             "[Default Applications]\ntext/plain=\n[Added Associations]\ntext/plain=\n",
		"empty value, spaces":     "[Default Applications]\r\ntext/plain =   \r\nx-scheme-handler/pad=\t \r\n",
		"empty value, at end":     "[Default Applications]\ntext/plain=",
		"semicolons only":         "[Default Applications]\ntext/plain=;\nx-scheme-handler/pad=;;\n[Added Associations]\ntext/plain= ;",
	} {
		t.Run(name, func(t *testing.T) {
			path := mimeappsHome(t)
			if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			for range 2 { // a second registration changes nothing
				if err := RegisterContext(context.Background(), mimeappsApp, mimeappsTypes); err != nil {
					t.Fatal(err)
				}
			}
			if d, err := Default("text/plain"); err != nil || d != "org.example.Pad.desktop" {
				b, _ := os.ReadFile(path)
				t.Errorf("Default = %q, %v\n%q", d, err, b)
			}
			if err := UnregisterContext(context.Background(), mimeappsApp); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(path)
			if err != nil || string(b) != before {
				t.Errorf("after removal: %v\n got %q\nwant %q", err, b, before)
			}
			if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
				t.Errorf("mode = %v", fi.Mode())
			}
		})
	}
}

// A file that registration created is removed again.
func TestMimeappsCreated(t *testing.T) {
	path := mimeappsHome(t)
	ctx := context.Background()
	if err := RegisterContext(ctx, mimeappsApp, mimeappsTypes); err != nil {
		t.Fatal(err)
	}
	if err := UnregisterContext(ctx, mimeappsApp); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("file left: %q %v", b, err)
	}
}

// Two programs, removed in either order, and lines written by others
// after registration.
func TestMimeappsShared(t *testing.T) {
	other := App{ID: "org.example.Other", Name: "Other", Exec: []string{"/bin/true"}}
	ctx := context.Background()
	for _, before := range []string{"", "[X]\nk=v", "[X]\nk=v\n"} {
		for _, order := range [][]App{{mimeappsApp, other}, {other, mimeappsApp}} {
			path := mimeappsHome(t)
			if before != "" {
				os.WriteFile(path, []byte(before), 0o644)
			}
			for _, a := range []App{mimeappsApp, other} {
				if err := RegisterContext(ctx, a, mimeappsTypes); err != nil {
					t.Fatal(err)
				}
			}
			for _, a := range order {
				if err := UnregisterContext(ctx, a); err != nil {
					t.Fatal(err)
				}
			}
			b, err := os.ReadFile(path)
			if before == "" && !errors.Is(err, fs.ErrNotExist) || string(b) != before {
				t.Errorf("before %q, %s first: got %q %v", before, order[0].ID, b, err)
			}
		}
	}

	path := mimeappsHome(t)
	if err := RegisterContext(ctx, mimeappsApp, mimeappsTypes); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	s := strings.Replace(string(b), "text/plain=", "image/png=a.desktop\ntext/plain=", 1) + "# note\n"
	os.WriteFile(path, []byte(s), 0o644)
	if err := UnregisterContext(ctx, mimeappsApp); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if got := string(b); !strings.Contains(got, "image/png=a.desktop\n") || !strings.Contains(got, "# note\n") || strings.Contains(got, "org.example.Pad") {
		t.Errorf("got %q", got)
	}
}

// Removal of a program with nothing in the file does not write it.
func TestMimeappsUntouched(t *testing.T) {
	path := mimeappsHome(t)
	const before = "[Default Applications]\r\ntext/plain=ed.desktop"
	os.WriteFile(path, []byte(before), 0o644)
	old, _ := os.Stat(path)
	if err := UnregisterContext(context.Background(), mimeappsApp); err != nil {
		t.Fatal(err)
	}
	now, _ := os.Stat(path)
	if b, _ := os.ReadFile(path); string(b) != before || !os.SameFile(old, now) {
		t.Errorf("rewritten: %q", b)
	}
}

// TestMimeappsRandom: files put together at random come back byte for
// byte, with one program or with two removed in either order.
func TestMimeappsRandom(t *testing.T) {
	path := mimeappsHome(t)
	d := env()
	rng := rand.New(rand.NewPCG(177, 1))
	pick := func(s ...string) string { return s[rng.IntN(len(s))] }
	mimes := []string{"text/plain", "x-scheme-handler/pad"}
	tried := 0
	for range 4000 {
		eol := pick("\n", "\n", "\r\n")
		var b strings.Builder
		b.WriteString(pick("", "", "", "\ufeff"))
		for range rng.IntN(12) {
			switch rng.IntN(6) {
			case 0, 1:
				b.WriteString(pick("", " ") + "[" + pick("Default Applications", "Added Associations", "Removed Associations", "X") + "]" + pick("", " "))
			case 2:
				b.WriteString(pick("", " ", "# note", "#"))
			default:
				b.WriteString(pick("text/plain", "image/png", "x-scheme-handler/pad") + pick("=", " = ", "=\t"))
				for range rng.IntN(4) {
					b.WriteString(pick("a.desktop", "b.desktop", "", " ", `x\;y`) + pick(";", ";", ""))
				}
			}
			b.WriteString(pick(eol, eol, eol, eol, "\n"))
		}
		before := b.String()
		if rng.IntN(3) == 0 {
			before = strings.TrimSuffix(strings.TrimSuffix(before, "\n"), "\r")
		}
		if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
			t.Fatal(err)
		}
		names := []string{"one.desktop", "two.desktop"}[:1+rng.IntN(2)]
		if err := setDefaults(d, names[0], mimes, true); err != nil {
			if now, _ := os.ReadFile(path); string(now) != before {
				t.Fatalf("%v, but changed\n%q\n%q", err, before, now)
			}
			continue // not a file of this format
		}
		tried++
		for _, n := range append(names[1:], names[len(names)-1]) {
			if err := setDefaults(d, n, mimes, true); err != nil {
				t.Fatal(err)
			}
		}
		reg, _ := os.ReadFile(path)
		if rng.IntN(2) == 0 {
			names[0], names[len(names)-1] = names[len(names)-1], names[0]
		}
		for _, n := range names {
			if err := setDefaults(d, n, nil, false); err != nil {
				t.Fatal(err)
			}
		}
		if now, err := os.ReadFile(path); err != nil || string(now) != before {
			t.Fatalf("%v removed in order %q\nbefore     %q\nregistered %q\nafter      %q", err, names, before, reg, now)
		}
	}
	if tried < 1000 {
		t.Errorf("only %d files could be read", tried)
	}
}

// An empty name in a list (radlib adds one behind itself to an empty
// value) is no program: Default goes on to the next list.
func TestDefaultSkipsEmptyName(t *testing.T) {
	path := mimeappsHome(t)
	os.WriteFile(path, []byte("[Default Applications]\ntext/plain=\n"), 0o644)
	if err := RegisterContext(context.Background(), mimeappsApp, mimeappsTypes); err != nil {
		t.Fatal(err)
	}
	apps := filepath.Join(os.Getenv("XDG_DATA_HOME"), "applications")
	if err := os.Remove(filepath.Join(apps, "org.example.Pad.desktop")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(apps, "ed.desktop"), nil, 0o644)
	os.WriteFile(filepath.Join(apps, "mimeapps.list"), []byte("[Default Applications]\ntext/plain=ed.desktop\n"), 0o644)
	if got, err := Default("text/plain"); err != nil || got != "ed.desktop" {
		t.Errorf("Default = %q, %v", got, err)
	}
}
