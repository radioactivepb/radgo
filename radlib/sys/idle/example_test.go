package idle_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/idle"
)

// Set a chat presence to "away" after five idle minutes or a lock.
func ExampleWatch() {
	events, err := idle.Watch(context.Background(), 5*time.Minute)
	if err != nil {
		log.Fatal(err)
	}
	for ev := range events {
		if ev.Idle || ev.Locked {
			fmt.Println("away")
		} else {
			fmt.Println("available")
		}
	}
}
