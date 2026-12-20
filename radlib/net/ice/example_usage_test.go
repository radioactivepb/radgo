package ice_test

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/net/ice"
)

// ParseCandidate reads a candidate line from signalling, such as one
// received in SDP, and rejects a truncated one.
func ExampleParseCandidate() {
	c, err := ice.ParseCandidate("a=candidate:1 1 udp 2130706431 192.0.2.10 54400 typ host")
	if err != nil {
		panic(err)
	}
	fmt.Println(c.Type, c.Address, c.Port, c.IsMDNS())

	_, err = ice.ParseCandidate("a=candidate:1 1 udp")
	fmt.Println(errors.Is(err, ice.ErrBadCandidate))
	// Output:
	// host 192.0.2.10 54400 false
	// true
}
