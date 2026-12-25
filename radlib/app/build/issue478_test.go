package build

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A step that failed is not up to date on the next run, though an earlier
// run succeeded with the same inputs (#478).
func TestFailedStepRunsAgain(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "dist", "data")
	var fail error
	runs := 0
	run := func(args ...string) error {
		b, _ := newTest(t, dir, append(args, "gen")...)
		b.Step("gen", func(context.Context, *Run) error {
			runs++
			if err := writeAtomic(out, []byte("half"), 0o644); err != nil {
				return err
			}
			if fail != nil {
				return fail
			}
			return writeAtomic(out, []byte("whole"), 0o644)
		}).Key("k").Outputs(out)
		return b.Run(context.Background())
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	fail = errors.New("boom")
	if err := run("-f"); err == nil {
		t.Fatal("no error")
	}
	fail, runs = nil, 0
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(out); err != nil || string(got) != "whole" || runs != 1 {
		t.Errorf("output %q, %v after %d runs", got, err, runs)
	}
}

// Two files of one name in an archive would replace each other (#479).
func TestArchiveSameName(t *testing.T) {
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "pad"), filepath.Join(dir, "sh", "pad"), filepath.Join(dir, "sh", "PAD")}
	for _, f := range files {
		writeFile(t, f, "x")
	}
	for _, c := range []struct {
		out   string
		files []string
		ok    bool
	}{
		{"a-linux-amd64.tar.gz", []string{files[0], files[1]}, false},
		{"a-linux-amd64.tar.gz", []string{files[0], files[0]}, true},
		{"a-windows-amd64.zip", []string{files[0], files[2]}, false},
		{"a-darwin-arm64.tar.gz", []string{files[0], files[2]}, false},
	} {
		err := writeArchive(filepath.Join(dir, "out", c.out), "a", c.files, 1, time.Time{})
		if ok := err == nil; ok != c.ok {
			t.Errorf("%s %v: %v", c.out, c.files, err)
		}
	}
}

// A redirect that turns an upload into a GET is an error (#479).
func TestRedirectKeepsMethod(t *testing.T) {
	for _, code := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/old" {
				http.Redirect(w, r, "/new", code)
			}
		}))
		c := secureClient(srv.Client())
		res, err := c.Post(srv.URL+"/old", "text/plain", strings.NewReader("x"))
		if err == nil {
			res.Body.Close()
			t.Errorf("%d: no error", code)
		}
		res, err = c.Get(srv.URL + "/old")
		if err != nil {
			t.Errorf("%d: GET: %v", code, err)
		} else {
			res.Body.Close()
		}
		srv.Close()
	}
}
