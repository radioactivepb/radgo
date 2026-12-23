package davsync

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/net/webdav"
)

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func page(token string, truncated bool, changed, removed []string) string {
	var b strings.Builder
	b.WriteString(`<D:multistatus xmlns:D="DAV:">`)
	for _, p := range changed {
		b.WriteString(`<D:response><D:href>` + p + `</D:href><D:propstat><D:prop><D:getetag>"1"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`)
	}
	for _, p := range removed {
		b.WriteString(`<D:response><D:href>` + p + `</D:href><D:status>HTTP/1.1 404 Not Found</D:status></D:response>`)
	}
	if truncated {
		b.WriteString(`<D:response><D:href>/c/</D:href><D:status>HTTP/1.1 507 Insufficient Storage</D:status></D:response>`)
	}
	b.WriteString(`<D:sync-token>` + token + `</D:sync-token></D:multistatus>`)
	return b.String()
}

func client(t *testing.T, pages func(n int) string) *webdav.Client {
	n := 0
	hc := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		rec.WriteHeader(207)
		rec.WriteString(pages(n))
		n++
		resp := rec.Result()
		resp.Request = r
		return resp, nil
	})}
	c, err := webdav.New("https://dav.example.com/c/", &webdav.Options{Client: hc})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCollectFinalState(t *testing.T) {
	pages := []string{
		page("t1", true, []string{"/c/a", "/c/b"}, []string{"/c/x"}),
		page("t2", true, []string{"/c/x"}, []string{"/c/a"}),
		page("t3", false, []string{"/c/b"}, nil),
	}
	c := client(t, func(n int) string { return pages[n] })
	ch, rm, tok, err := Collect(context.Background(), c, "", "t0")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(ch) != "[/c/b /c/x]" || fmt.Sprint(rm) != "[/c/a]" || tok != "t3" {
		t.Errorf("changed %v removed %v token %s", ch, rm, tok)
	}
}

func TestCollectBounded(t *testing.T) {
	c := client(t, func(n int) string { return page(fmt.Sprint("t", n), true, []string{fmt.Sprint("/c/", n)}, nil) })
	if _, _, _, err := Collect(context.Background(), c, "", ""); !errors.Is(err, webdav.ErrTooLarge) {
		t.Errorf("endless truncation: %v", err)
	}
	c = client(t, func(int) string { return page("same", true, nil, nil) })
	if _, _, _, err := Collect(context.Background(), c, "", "same"); !errors.Is(err, webdav.ErrBadResponse) {
		t.Errorf("no progress: %v", err)
	}
}
