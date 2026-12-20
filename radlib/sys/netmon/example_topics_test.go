package netmon_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/sys/netmon"
)

// One-off check of the network state.
func ExampleCheck() {
	st, err := netmon.Check(context.Background())
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Println("online:", st.Online, "connectivity:", st.Connectivity, "metered:", st.Metered)
}

// Follow changes, for example to pause big downloads on a metered link.
func ExampleMonitor() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m, err := netmon.New(ctx)
	if err != nil {
		log.Print(err)
		return
	}
	defer m.Close()
	fmt.Println("now:", m.Status().Connectivity)
	for st := range m.Changes() {
		if st.Metered {
			fmt.Println("metered: pause downloads")
		}
	}
}
