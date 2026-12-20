package psl

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

func TestOfficial(t *testing.T) {
	f, err := os.Open("testdata/test_psl.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "checkPublicSuffix(") {
			continue
		}
		args := strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, "checkPublicSuffix("), ");"), ",")
		unq := func(s string) (string, bool) {
			s = strings.TrimSpace(s)
			if s == "null" {
				return "", false
			}
			return strings.Trim(s, "'"), true
		}
		in, ok := unq(args[0])
		want, _ := unq(args[1])
		if !ok {
			continue
		}
		n++
		got, err := RegistrableDomain(in)
		if err != nil {
			got = ""
		}
		if got != want {
			t.Errorf("RegistrableDomain(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	t.Logf("%d cases", n)
}

func TestPublicSuffix(t *testing.T) {
	for in, want := range map[string]string{
		"www.example.co.uk": "co.uk", "foo.github.io": "github.io", "a.b.example": "example",
		"www.ck": "ck", "x.y.ck": "y.ck",
	} {
		got, _, err := PublicSuffix(in)
		if err != nil || got != want {
			t.Errorf("PublicSuffix(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, icann, _ := PublicSuffix("foo.github.io"); icann {
		t.Error("github.io reported as ICANN")
	}
	if !IsPublicSuffix("co.uk") || IsPublicSuffix("bbc.co.uk") {
		t.Error("IsPublicSuffix")
	}
}

// A lookup only looks at as many trailing labels as the longest rule has,
// so a hostile domain with a great many labels costs no more.
func TestManyLabels(t *testing.T) {
	d := strings.Repeat("a.", 200000) + "example.co.uk"
	if got, err := RegistrableDomain(d); err != nil || got != "example.co.uk" {
		t.Errorf("RegistrableDomain = %q, %v", got, err)
	}
	if s, icann, err := PublicSuffix(d); err != nil || s != "co.uk" || !icann {
		t.Errorf("PublicSuffix = %q, %v, %v", s, icann, err)
	}
}
