package assoc

import (
	"net/url"
	"path/filepath"
	"runtime"
	"testing"
)

// SYS-8: Targets turns a file: URL into a path with
// filepath.FromSlash(u.Path). For the Windows form file:///C:/dir/a.txt
// u.Path is "/C:/dir/a.txt", so the result on Windows is `\C:\dir\a.txt`,
// which is not a usable path. The check of u.Path below runs anywhere; the
// second half only on Windows.
func TestIssue378TargetsWindowsFileURL(t *testing.T) {
	u, err := url.Parse("file:///C:/dir/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/C:/dir/a.txt" {
		t.Fatalf("u.Path = %q", u.Path)
	}
	if runtime.GOOS != "windows" {
		t.Skip("the wrong path only shows on Windows; see assoc.go:103")
	}
	_, files := Targets([]string{"file:///C:/dir/a.txt"}, "")
	if len(files) != 1 || !filepath.IsAbs(files[0]) || files[0] != `C:\dir\a.txt` {
		t.Fatalf("Targets(file:///C:/dir/a.txt) = %q, want [C:\\dir\\a.txt]", files)
	}
}

// fileURLPath gives Windows paths for drive-letter and UNC file: URLs, on
// any system, and refuses a foreign host where there are no UNC paths.
func TestIssue378FileURLPath(t *testing.T) {
	for _, c := range []struct {
		url, goos, want string
		ok              bool
	}{
		{"file:///C:/dir/a.txt", "windows", `C:\dir\a.txt`, true},
		{"file://localhost/d:/a%20b.txt", "windows", `d:\a b.txt`, true},
		{"file://server/share/a.txt", "windows", `\\server\share\a.txt`, true},
		{"file:///home/u/a.txt", "linux", "/home/u/a.txt", true},
		{"file://localhost/home/u/a.txt", "darwin", "/home/u/a.txt", true},
		{"file://server/share/a.txt", "linux", "/share/a.txt", false},
	} {
		u, err := url.Parse(c.url)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := fileURLPath(u, c.goos); got != c.want || ok != c.ok {
			t.Errorf("fileURLPath(%s, %s) = %q, %v; want %q, %v", c.url, c.goos, got, ok, c.want, c.ok)
		}
	}
	if runtime.GOOS != "windows" {
		urls, files := Targets([]string{"file://server/share/a.txt"}, "")
		if len(files) != 0 || len(urls) != 1 {
			t.Errorf("Targets(file://server/...) = %v, %q; want it with the URLs", urls, files)
		}
	}
}
