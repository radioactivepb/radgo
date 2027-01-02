package mdns_test

import (
	"context"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/net/mdns"
)

// Publish a service on the local link; Close says goodbye.
func ExampleResponder_RegisterService() {
	r, err := mdns.NewResponder(nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	svc, err := r.RegisterService(ctx, mdns.Service{
		Instance: "Kitchen notes",
		Service:  "_notes._tcp",
		Port:     8080,
		Text:     []string{"version=2"},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("registered as", svc.Instance) // "Kitchen notes (2)" if the name was taken
}

// Watch for instances of a service type for ten seconds and resolve each
// new one.
func ExampleBrowse() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	events, err := mdns.Browse(ctx, "_notes._tcp", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for ev := range events {
		if ev.Removed {
			fmt.Println("gone:", ev.Instance)
			continue
		}
		rctx, rcancel := context.WithTimeout(ctx, 3*time.Second)
		s, err := mdns.ResolveService(rctx, ev.Instance, ev.Service, nil)
		rcancel()
		if err != nil {
			fmt.Println(ev.Instance, err)
			continue
		}
		fmt.Println(s.Instance, s.Host, s.Port, s.Addrs, s.Text)
	}
}
