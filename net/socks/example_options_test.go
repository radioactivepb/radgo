package socks_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"time"

	"git.radon.win/radon/radlib-go/v2/net/socks"
)

// Pick the protocol with the URL scheme; user info enables RFC 1929 login.
func ExampleNewDialer() {
	u, err := url.Parse("socks5://user:pass@proxy.example:1080")
	if err != nil {
		log.Fatal(err)
	}
	d, err := socks.NewDialer(u, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(d != nil)

	_, err = socks.NewDialer(&url.URL{Scheme: "http", Host: "proxy.example"}, nil)
	fmt.Println(errors.Is(err, socks.ErrUnsupportedScheme))
	// Output:
	// true
	// true
}

// Dial a target through the proxy and tell proxy refusals from other errors.
func ExampleDialer_DialContext() {
	u, _ := url.Parse("socks5h://127.0.0.1:1080")
	d, err := socks.NewDialer(u, nil)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, err := d.DialContext(ctx, "tcp", "example.com:80")
	var re *socks.ReplyError
	switch {
	case errors.As(err, &re):
		log.Printf("proxy refused the request: code %d", re.Code)
	case errors.Is(err, socks.ErrAuth):
		log.Print("bad proxy credentials")
	case err != nil:
		log.Print(err)
	default:
		defer conn.Close()
	}
}

// Options control how the proxy itself is reached and how names resolve.
func ExampleOptions() {
	u, _ := url.Parse("socks5://127.0.0.1:1080")
	d, err := socks.NewDialer(u, &socks.Options{
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var nd net.Dialer
			nd.Timeout = 5 * time.Second
			return nd.DialContext(ctx, network, addr)
		},
		LookupIP: func(ctx context.Context, network, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, network, host)
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	_ = d
}
