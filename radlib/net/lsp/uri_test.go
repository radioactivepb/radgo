package lsp

import (
	"errors"
	"testing"
)

func TestURIRoundTrip(t *testing.T) {
	for _, c := range []struct {
		path    string
		windows bool
		uri     URI
	}{
		{"/home/me/src/main.go", false, "file:///home/me/src/main.go"},
		{"/tmp/a b/ü#1.go", false, "file:///tmp/a%20b/%C3%BC%231.go"},
		{`C:\Users\me\a b.go`, true, "file:///C:/Users/me/a%20b.go"},
		{`c:\x.go`, true, "file:///C:/x.go"},
		{`\\server\share\dir\x.go`, true, "file://server/share/dir/x.go"},
	} {
		got := fileURI(c.path, c.windows)
		if got != c.uri {
			t.Errorf("fileURI(%q) = %q, want %q", c.path, got, c.uri)
		}
		back, err := uriPath(got, c.windows)
		want := c.path
		if c.windows && want[1] == ':' {
			want = "C" + want[1:]
		}
		if err != nil || back != want {
			t.Errorf("uriPath(%q) = %q, %v; want %q", got, back, err, want)
		}
	}
	if _, err := uriPath("untitled:Untitled-1", false); !errors.Is(err, ErrUnsupported) {
		t.Errorf("untitled: err = %v", err)
	}
	if _, err := uriPath("file://host/x", false); !errors.Is(err, ErrUnsupported) {
		t.Errorf("host on unix: err = %v", err)
	}
	if p, err := uriPath("file://localhost/x", false); err != nil || p != "/x" {
		t.Errorf("localhost: %q %v", p, err)
	}
}

func TestURINormalize(t *testing.T) {
	for _, c := range [][2]URI{
		{"file:///c%3A/a/b.go", "file:///C:/a/b.go"},
		{"file:///c:/a/b.go", "file:///C:/a/b.go"},
		{"file:///C:/a%20b.go", "file:///C:/a%20b.go"},
		{"FILE://localhost/x/%79.go", "file:///x/y.go"},
		{"untitled:Untitled-1", "untitled:Untitled-1"},
	} {
		if got := c[0].Normalize(); got != c[1] {
			t.Errorf("Normalize(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}
