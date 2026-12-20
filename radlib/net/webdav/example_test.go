package webdav_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/webdav"
)

// exampleServer answers like a small WebDAV server holding /notes/todo.md.
func exampleServer() *httptest.Server {
	etag := `"v1"`
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "PROPFIND":
			w.WriteHeader(207)
			io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:">
 <d:response><d:href>/notes/</d:href><d:propstat><d:prop>
  <d:resourcetype><d:collection/></d:resourcetype></d:prop>
  <d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
 <d:response><d:href>/notes/todo.md</d:href><d:propstat><d:prop>
  <d:resourcetype/><d:getcontentlength>11</d:getcontentlength>
  <d:getetag>`+etag+`</d:getetag></d:prop>
  <d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>
</d:multistatus>`)
		case "PUT":
			if m := r.Header.Get("If-Match"); m != "" && m != etag {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			etag = `"v2"`
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
}

func Example() {
	srv := exampleServer()
	defer srv.Close()
	ctx := context.Background()

	c, err := webdav.New(srv.URL+"/notes/", &webdav.Options{Username: "me", Password: "secret"})
	if err != nil {
		fmt.Println(err)
		return
	}
	list, err := c.List(ctx, "")
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, r := range list {
		fmt.Println(r.Path, r.Length, r.ETag)
	}

	// Write only if nobody changed the file since it was listed.
	etag, err := c.Put(ctx, "todo.md", strings.NewReader("- buy milk\n"),
		&webdav.PutOptions{Cond: webdav.Conditions{IfMatch: list[0].ETag}})
	fmt.Println(etag, err)

	// The same ETag again is now stale.
	_, err = c.Put(ctx, "todo.md", strings.NewReader("- buy eggs\n"),
		&webdav.PutOptions{Cond: webdav.Conditions{IfMatch: list[0].ETag}})
	fmt.Println(errors.Is(err, webdav.ErrPreconditionFailed))
	// Output:
	// /notes/todo.md 11 "v1"
	// "v2" <nil>
	// true
}

// A sync loop: keep the token between runs; start over from "" when the
// server no longer accepts it.
func ExampleClient_Sync() {
	srv := exampleServer()
	defer srv.Close()
	ctx := context.Background()
	c, _ := webdav.New(srv.URL+"/notes/", nil)

	token := "" // loaded from the app's state
	for {
		res, err := c.Sync(ctx, "", token, nil)
		if errors.Is(err, webdav.ErrSyncTokenInvalid) {
			token = ""
			continue
		}
		if errors.Is(err, webdav.ErrNotDAV) {
			fmt.Println("no sync-collection: compare ETags from List instead")
			return
		}
		if err != nil {
			fmt.Println(err)
			return
		}
		for _, r := range res.Changed {
			fmt.Println("changed", r.Path)
		}
		for _, p := range res.Removed {
			fmt.Println("removed", p)
		}
		token = res.Token
		if !res.Truncated {
			break
		}
	}
	// Output:
	// no sync-collection: compare ETags from List instead
}

func ExampleClient_FS() {
	srv := exampleServer()
	defer srv.Close()
	c, _ := webdav.New(srv.URL+"/", nil)
	fsys := c.FS("notes")
	defer fsys.Close()
	entries, err := fsys.ReadDir(".")
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, e := range entries {
		info, _ := e.Info()
		fmt.Println(e.Name(), info.Size())
	}
	// Output:
	// todo.md 11
}
