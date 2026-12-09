package httpcache_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"

	"git.radon.win/radon/radlib-go/net/httpcache"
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
