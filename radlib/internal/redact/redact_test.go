package redact

import (
	"strings"
	"testing"
)

func TestURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://me:s3cret@example.org/f?x=1": "https://me:xxxxx@example.org/f?x=1",
		"https://me:s3%zzcret@example.org/f":  "https://me:xxxxx@example.org/f",
		"https://me:s3/cret@example.org/f":    "https://me:xxxxx@example.org/f",
		"https://me:12#s3cret@example.org/f":  "https://me:xxxxx@example.org/f",
		"https://me@example.org/f":            "https://me@example.org/f",
		"https://example.org:80/f":            "https://example.org:80/f",
		"https://example.org/a@b":             "https://example.org/a@b",
		"":                                    "",
	} {
		if got := URL(in); got != want {
			t.Errorf("URL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParse(t *testing.T) {
	u, err := Parse("https://me:s3cret@example.org/f")
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := u.User.Password(); p != "s3cret" {
		t.Errorf("password %q", p)
	}
	for _, in := range []string{"https://me:s3%zzcret@example.org/f", "https://me:s3/cret@example.org/f"} {
		_, err := Parse(in)
		if err == nil || strings.Contains(err.Error(), "s3") || !strings.Contains(err.Error(), "example.org") {
			t.Errorf("Parse(%q): %v", in, err)
		}
	}
	if _, err := Parse("https://example.org/%zz"); err == nil || !strings.Contains(err.Error(), "%zz") {
		t.Errorf("an error without a password lost its reason: %v", err)
	}
}
