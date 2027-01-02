package mdns_test

import (
	"context"
	"fmt"
	"net/netip"
	"time"

	"git.radon.win/radon/radgo/radlib/net/mdns"
)

// Publish a random name for a local address, then resolve it as a peer on
// the same link would.
func Example() {
	r, err := mdns.NewResponder(nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer r.Close()
	r.Register("0b6e8c1d-4f2a-4c3b-9d5e-6f7a8b9c0d1e.local", netip.MustParseAddr("192.168.1.20"))

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	addr, err := mdns.Resolve(ctx, "0b6e8c1d-4f2a-4c3b-9d5e-6f7a8b9c0d1e.local", nil)
	fmt.Println(addr, err)
}
