package socks

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
)

// TestServerWithCurl drives Server with curl, a SOCKS client written by
// someone else. Every target ends up on loopback.
func TestServerWithCurl(t *testing.T) {
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("no curl")
	}
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		io.WriteString(w, r.Host+" "+string(b))
	}))
	defer web.Close()
	_, port, err := net.SplitHostPort(web.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan string, 16)
	srv := &Server{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		asked <- addr
		host, p, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if host == "name.invalid" || host == "::1" {
			host = "127.0.0.1"
		}
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(host, p))
	}}
	proxy := listen(t, func(c net.Conn) { srv.ServeConn(c) })
	for _, c := range []struct{ scheme, host string }{
		{"socks5h://", "name.invalid"},
		{"socks5h://user:pw@", "127.0.0.1"},
		{"socks5://", "127.0.0.1"},
		{"socks5h://", "[::1]"},
	} {
		// -q: no curlrc; --noproxy "": no NO_PROXY from the environment.
		out, err := exec.Command(curl, "-q", "-sS", "-m", "20", "--noproxy", "", "-x", c.scheme+proxy,
			"--data-binary", "body", "http://"+c.host+":"+port+"/").CombinedOutput()
		if want := c.host + ":" + port + " body"; err != nil || string(out) != want {
			t.Errorf("%s%s: %q %v, want %q", c.scheme, c.host, out, err, want)
			continue
		}
		if got, want := <-asked, c.host+":"+port; got != want {
			t.Errorf("Dial asked for %q, want %q", got, want)
		}
	}
}
