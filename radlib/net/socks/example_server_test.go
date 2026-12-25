package socks_test

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"

	"git.radon.win/radon/radgo/radlib/net/socks"
)

// Serve SOCKS5 on loopback and connect through it. Here the server dials
// targets itself; with an SSH client's Dial it is "ssh -D".
func ExampleServer() {
	// Something to reach.
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	defer target.Close()
	go func() {
		c, err := target.Accept()
		if err != nil {
			return
		}
		io.WriteString(c, "hello")
		c.Close()
	}()

	// The proxy. Loopback only: it asks no one for a password.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	defer ln.Close()
	srv := &socks.Server{Dial: (&net.Dialer{}).DialContext}
	go srv.Serve(ln)

	d, err := socks.NewDialer(&url.URL{Scheme: "socks5h", Host: ln.Addr().String()}, nil)
	if err != nil {
		log.Fatal(err)
	}
	c, err := d.DialContext(context.Background(), "tcp", target.Addr().String())
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	b, err := io.ReadAll(c)
	fmt.Println(string(b), err)
	// Output: hello <nil>
}
