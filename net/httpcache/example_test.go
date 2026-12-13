package httpcache_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"

	"git.radon.win/radon/radlib-go/v2/net/cookiejar"
	"git.radon.win/radon/radlib-go/v2/net/httpcache"
)

// A caching http.RoundTripper (RFC 9111): the second request is answered
// from the cache.
func Example() {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Cache-Control", "max-age=60")
		io.WriteString(w, "fresh data")
	}))
	defer srv.Close()

	client := &http.Client{Transport: &httpcache.Transport{Store: &httpcache.MemoryStore{}}}
	for range 2 {
		resp, err := client.Get(srv.URL)
		if err != nil {
			panic(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		fmt.Println(string(b), resp.Header.Get("Cache-Status"))
	}
	fmt.Println("server hits:", hits)
	// Output:
	// fresh data radlib; fwd=miss; stored
	// fresh data radlib; hit
	// server hits: 1
}

// Reading and removing the Transport's own Cache-Status member. The origin
// server's (or an upstream cache's) members come first and are kept.
func ExampleCutCacheStatus() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=60")
		w.Header().Set("Cache-Status", "OriginCache; hit")
		io.WriteString(w, "data")
	}))
	defer srv.Close()

	client := &http.Client{Transport: &httpcache.Transport{}}
	resp, err := client.Get(srv.URL)
	if err != nil {
		panic(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	fmt.Println(resp.Header.Get("Cache-Status"))
	m, _ := httpcache.CacheStatusMember(resp.Header, httpcache.CacheStatusName)
	fmt.Println(m)
	m, ok := httpcache.CutCacheStatus(resp.Header, httpcache.CacheStatusName)
	fmt.Println(m, ok)
	fmt.Println(resp.Header.Get("Cache-Status"))
	// Output:
	// OriginCache; hit, radlib; fwd=miss; stored
	// radlib; fwd=miss; stored
	// radlib; fwd=miss; stored true
	// OriginCache; hit
}

// The HTTP client most applications want: net/http with a disk cache and
// a cookie jar. The second request is answered from the cache and the
// cookie the server set is sent back.
func Example_client() {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if _, err := r.Cookie("session"); err != nil {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "1"})
		}
		w.Header().Set("Cache-Control", "max-age=60")
		io.WriteString(w, "<rss/>")
	}))
	defer srv.Close()

	dir, err := os.MkdirTemp("", "httpcache-example")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)

	client := &http.Client{
		Transport: &httpcache.Transport{Store: &httpcache.DiskStore{Dir: dir}},
		Jar:       cookiejar.New(nil),
	}
	get := func(path string) {
		resp, err := client.Get(srv.URL + path)
		if err != nil {
			panic(err)
		}
		b, _ := io.ReadAll(resp.Body) // read to the end so it is stored
		resp.Body.Close()
		fmt.Println(string(b), resp.Header.Get("Cache-Status"))
	}
	get("/feed")
	get("/feed")
	get("/other")
	u, _ := url.Parse(srv.URL)
	fmt.Println("cookies:", len(client.Jar.Cookies(u)), "server hits:", hits)
	// Output:
	// <rss/> radlib; fwd=miss; stored
	// <rss/> radlib; hit
	// <rss/> radlib; fwd=miss; stored
	// cookies: 1 server hits: 2
}
