package netmon_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/sys/netmon"
)

// Pause syncing while offline and skip big downloads on metered links.
func Example() {
	m, err := netmon.New(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	defer m.Close()
	apply := func(st netmon.Status) {
		switch {
		case !st.Online:
			fmt.Println("offline: pause sync")
		case st.Connectivity == netmon.Portal:
			fmt.Println("sign in to the network first")
		case st.Metered:
			fmt.Println("metered: sync text only")
		default:
			fmt.Println("online: sync everything")
		}
	}
	apply(m.Status())
	for st := range m.Changes() {
		apply(st)
	}
}
