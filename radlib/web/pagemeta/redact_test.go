package pagemeta

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestErrorsHidePassword(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	defer ts.Close()
	for _, u := range []string{strings.Replace(ts.URL, "http://", "http://me:s3cret@", 1), "http://me:s3cret%zz@localhost/"} {
		_, err := Fetch(context.Background(), u, nil)
		if err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%v", err)
		}
		var se *StatusError
		if errors.As(err, &se) && strings.Contains(se.URL, "s3cret") {
			t.Errorf("StatusError.URL is %s", se.URL)
		}
	}
}

// The user name and password for a page get it and its manifest, and are not
// in the Page, which programs store and show. Another origin gets none.
func TestPageHidesPassword(t *testing.T) {
	manifest := `{"icons":[{"src":"m.png"}]}`
	asked := make(chan string, 1)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.Header.Get("Authorization")
		io.WriteString(w, manifest)
	}))
	defer other.Close()
	link := "/app.webmanifest"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "me" || p != "s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/r" {
			io.WriteString(w, manifest)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<link rel=icon href=i.png><link rel=canonical href="?c"><link rel=manifest href="`+link+`">
			<link rel=alternate type="application/rss+xml" href=feed><link rel=alternate type="application/json+oembed" href=o>
			<meta property=og:image content=/p.jpg><meta property=og:video content=v.mp4>`)
	}))
	defer ts.Close()
	page := strings.Replace(ts.URL, "http://", "http://me:s3cret@", 1) + "/r"
	p, err := Fetch(context.Background(), page, &Options{FollowManifest: true})
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprintf("%+v", *p); strings.Contains(s, "s3cret") || strings.Contains(s, "me@") {
		t.Errorf("the Page holds the password: %s", s)
	}
	if p.URL != ts.URL+"/r" || p.Canonical != ts.URL+"/r?c" || len(p.Images) != 1 || len(p.Videos) != 1 || len(p.Feeds) != 1 || len(p.OEmbed) != 1 {
		t.Errorf("Page = %+v", p)
	}
	if n := len(p.Icons); n != 2 || p.Icons[1].URL != ts.URL+"/m.png" {
		t.Errorf("icons %+v: the manifest did not get the password, or its icons did", p.Icons)
	}

	link = other.URL + "/app.webmanifest"
	if p, err = Fetch(context.Background(), page, &Options{FollowManifest: true}); err != nil || len(p.Icons) != 2 {
		t.Fatalf("%+v, %v", p, err)
	}
	if got := <-asked; got != "" {
		t.Errorf("another origin got %q", got)
	}
}
