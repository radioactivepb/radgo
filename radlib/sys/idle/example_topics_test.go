package idle_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radlib-go/v2/sys/idle"
)

// How long since the last keyboard or mouse input.
func ExampleTime() {
	d, err := idle.Time(context.Background())
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Println("idle for", d)
}

// Is the screen locked?
func ExampleLocked() {
	locked, err := idle.Locked(context.Background())
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Println("locked:", locked)
}
