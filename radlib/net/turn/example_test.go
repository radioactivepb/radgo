package turn_test

import (
	"context"
	"fmt"
	"net"
	"time"

	"git.radon.win/radon/radgo/radlib/net/turn"
)

// Allocate a relayed address and send a datagram to a peer through it.
func ExampleAllocate() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	relay, err := turn.Allocate(ctx, turn.Config{
		Server:   "turn.example.com:3478",
		Username: "user",
		Password: "secret",
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer relay.Close()
	fmt.Println("peers can reach us at", relay.RelayedAddr())

	peer := &net.UDPAddr{IP: net.IPv4(198, 51, 100, 7), Port: 5000}
	relay.WriteTo([]byte("hello"), peer)

	buf := make([]byte, 1500)
	relay.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, from, err := relay.ReadFrom(buf)
	if err == nil {
		fmt.Printf("%s says %q\n", from, buf[:n])
	}
}
