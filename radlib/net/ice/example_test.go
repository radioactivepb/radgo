package ice_test

import (
	"context"
	"fmt"
	"time"

	"git.radon.win/radon/radlib-go/v2/net/ice"
)

// Connect two agents in one process. In a real application each side runs
// on its own host and the candidates and credentials travel over your
// signalling channel (for WebRTC, inside SDP).
func Example() {
	cfg := ice.Config{IncludeLoopback: true}
	alice, _ := ice.NewAgent(cfg)
	bob, _ := ice.NewAgent(cfg)
	defer alice.Close()
	defer bob.Close()

	// Trickle candidates to the other side as they are found.
	alice.OnCandidate(func(c *ice.Candidate) {
		if c != nil {
			bob.AddRemoteCandidate(*c)
		}
	})
	bob.OnCandidate(func(c *ice.Candidate) {
		if c != nil {
			alice.AddRemoteCandidate(*c)
		}
	})
	alice.SetRemoteCredentials(bob.LocalCredentials())
	bob.SetRemoteCredentials(alice.LocalCredentials())
	alice.Gather()
	bob.Gather()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go bob.Connect(ctx, false)
	conn, err := alice.Connect(ctx, true)
	if err != nil {
		fmt.Println(err)
		return
	}
	conn.Write([]byte("hello"))
	fmt.Println(alice.State())
	// Output: connected
}
