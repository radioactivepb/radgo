package mdns_test

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"git.radon.win/radon/radgo/radlib/net/mdns"
)

// Resolve needs a deadline; without an answer it returns ErrNotFound.
func ExampleResolve() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addr, err := mdns.Resolve(ctx, "printer.local", nil)
	switch {
	case errors.Is(err, mdns.ErrNotFound):
		fmt.Println("nobody answered")
	case err != nil:
		fmt.Println(err)
	default:
		fmt.Println(addr)
	}
}

// Publish several addresses for one name, and withdraw it later.
func ExampleResponder_Register() {
	r, err := mdns.NewResponder(nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer r.Close()
	name := "7f0c2e3a-1b2c-4d5e-8f90-a1b2c3d4e5f6.local"
	r.Register(name, netip.MustParseAddr("192.168.1.20"), netip.MustParseAddr("fe80::1"))
	// ... signal name to the peer instead of the address ...
	r.Unregister(name)
}

// The multicast groups and port are exported for firewall rules and logs.
func ExamplePort() {
	fmt.Println(mdns.Port, mdns.GroupIPv4, mdns.GroupIPv6)
	// Output: 5353 224.0.0.251:5353 [ff02::fb]:5353
}
