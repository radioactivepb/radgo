package power_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/power"
)

// Show the battery state.
func ExampleRead() {
	st, err := power.Read(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	if st.Percent < 0 {
		fmt.Println("no battery")
		return
	}
	fmt.Printf("%.0f%%, on battery: %v, power saver: %v\n", st.Percent, st.OnBattery, st.PowerSaver)
	for _, b := range st.Batteries {
		fmt.Println(b.Name, b.State, b.TimeToEmpty)
	}
}

// Keep the screen on while something plays.
func ExampleInhibit() {
	release, err := power.Inhibit(context.Background(), power.InhibitIdle, "Playing a video")
	if err != nil {
		log.Print("can't keep the screen on: ", err)
		return
	}
	defer release()
	// ... play ...
}

// React to sleep, wake and battery changes.
func ExampleWatch() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, err := power.Watch(ctx, time.Minute)
	if err != nil {
		log.Fatal(err)
	}
	for ev := range events {
		switch ev.Kind {
		case power.Sleeping:
			fmt.Println("going to sleep: save state")
		case power.Resumed:
			fmt.Println("woke up after", ev.Slept, ": reconnect")
		case power.Changed:
			fmt.Printf("battery %.0f%%\n", ev.Status.Percent)
		}
	}
}
