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
