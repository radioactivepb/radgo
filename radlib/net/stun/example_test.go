package stun_test

import (
	"context"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/net/stun"
)

// Discover the public address of this host as a STUN server sees it.
func ExampleDiscover() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	addr, err := stun.Discover(ctx, "stun.l.google.com:19302")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("public address:", addr)
}

// Build an ICE connectivity check with short-term credentials and parse it
// back on the other side.
func ExampleBuilder() {
	req := stun.NewRequest(stun.MethodBinding).
		AddString(stun.AttrUsername, "remote:local").
		AddUint32(stun.AttrPriority, 0x6e0001ff).
		AddUint64(stun.AttrICEControlling, 42).
		AddFlag(stun.AttrUseCandidate).
		AddIntegrity([]byte("remote-password")).
		AddFingerprint().
		Bytes()

	m, err := stun.Parse(req)
	if err != nil {
		panic(err)
	}
	fmt.Println(m.Type)
	fmt.Println(m.CheckFingerprint() == nil, m.CheckIntegrity([]byte("remote-password")) == nil)
	user, _ := m.String(stun.AttrUsername)
	fmt.Println(user, m.Has(stun.AttrUseCandidate))
	// Output:
	// Binding request
	// true true
	// remote:local true
}
