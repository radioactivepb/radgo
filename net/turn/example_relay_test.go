package turn_test

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"git.radon.win/radon/radlib-go/v2/net/turn"
)

// Use TURN over TLS (port 5349 by default) and tell bad credentials apart.
func ExampleConfig() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	relay, err := turn.Allocate(ctx, turn.Config{
		Server:    "turn.example.com",
		Network:   "tls",
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		Username:  "user",
		Password:  "secret",
		Software:  "my-app/1.0",
		Lifetime:  5 * time.Minute,
	})
	if errors.Is(err, turn.ErrAuth) {
		fmt.Println("wrong username or password")
		return
	}
	if err != nil {
		fmt.Println(err)
		return
	}
	defer relay.Close()
	fmt.Println("server sees us as", relay.MappedAddr())
}

// A peer's packets are dropped until a permission exists for its address.
func ExampleRelay_CreatePermission() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	relay, err := turn.Allocate(ctx, turn.Config{Server: "turn.example.com:3478", Username: "user", Password: "secret"})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer relay.Close()
	if err := relay.CreatePermission(ctx, netip.MustParseAddr("198.51.100.7")); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("relay", relay.RelayedAddr(), "via", relay.ServerAddr())
}

// Closing a relay makes further use fail with ErrClosed.
func ExampleRelay_Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	relay, err := turn.Allocate(ctx, turn.Config{Server: "turn.example.com:3478", Username: "user", Password: "secret"})
	if err != nil {
		fmt.Println(err)
		return
	}
	relay.Close()
	_, err = relay.WriteTo([]byte("x"), nil)
	fmt.Println(errors.Is(err, turn.ErrClosed))
}
