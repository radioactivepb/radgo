package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/sketch/web/wpt/server"
)

// A test that needs cross-origin requests gets a Target and points its
// client's dialer and CA pool at it. (Compile-only: Connect is a sketch.)
func ExampleConnect() {
	var t *testing.T // the test's *testing.T

	srv := server.Connect(t, nil /* the Suite's FS */)
	tr := &http.Transport{DialContext: srv.DialContext}
	tr.TLSClientConfig = nil // set RootCAs: srv.RootCAs()
	_ = tr
	fmt.Println(srv.URL("https", "www1.web-platform.test", 0, "/fetch/api/resources/inspect-headers.py"))
}

// The hosts every Target answers for.
func ExampleDefaultHosts() {
	fmt.Println(len(server.DefaultHosts), server.DefaultHosts[0], server.DefaultHosts[6])
	// Output: 14 web-platform.test not-web-platform.test
}
