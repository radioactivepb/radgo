package url

import (
	"strings"
	"testing"
)

// Parsing must stay linear in the length of the input: data: URLs are
// routinely megabytes long. Each case here took minutes when the parser
// grew its strings one character at a time.
func TestLongInputs(t *testing.T) {
	const n = 1 << 20
	body := strings.Repeat("a b\u00e9", n/4)

	u, err := Parse("data:text/plain," + body + " #" + body)
	if err != nil {
		t.Fatal(err)
	}
	wantPath := "text/plain," + strings.Repeat("a b%C3%A9", n/4) + "%20"
	if !u.Opaque || u.Path[0] != wantPath {
		t.Errorf("opaque path: %d bytes, want %d", len(u.Path[0]), len(wantPath))
	}
	if want := strings.Repeat("a%20b%C3%A9", n/4); u.Fragment == nil || *u.Fragment != want {
		t.Error("fragment differs")
	}

	// A space before ? or # is the only one an opaque path escapes.
	u, err = Parse("x:a b ?q")
	if err != nil || u.Path[0] != "a b%20" || u.Query == nil || *u.Query != "q" {
		t.Errorf("x:a b ?q: %+v, %v", u, err)
	}

	// Every @ but the last belongs to the userinfo.
	u, err = Parse("http://u:p" + strings.Repeat("@", n/8) + "example.com/")
	if err != nil {
		t.Fatal(err)
	}
	if u.Username != "u" || u.Password != "p"+strings.Repeat("%40", n/8-1) || u.Hostname() != "example.com" {
		t.Errorf("userinfo: username %q, password of %d bytes, host %q", u.Username, len(u.Password), u.Hostname())
	}

	u, _ = Parse("http://example.com/")
	u.SetHash(body)
	if want := "#" + strings.Repeat("a%20b%C3%A9", n/4); u.Hash() != want {
		t.Error("SetHash differs")
	}
}
