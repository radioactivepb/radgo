package instance_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/app/instance"
)

// Keep one instance; later launches hand their arguments over and exit.
func Example() {
	inst, err := instance.Start("org.example.App", os.Args[1:])
	if errors.Is(err, instance.ErrRunning) {
		os.Exit(0)
	}
	if err != nil {
		log.Fatal(err)
	}
	defer inst.Close()
	for msg := range inst.Messages() {
		fmt.Println("open", msg.Args, "relative to", msg.Dir)
		// On Wayland, pass msg.ActivationToken to xdg-activation to
		// raise the window.
		msg.Reply(nil)
	}
}

// A command-line remote control: ask the running app a question.
func ExampleCall() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	reply, err := instance.Call(ctx, "org.example.App", nil,
		instance.Message{Data: []byte("status")})
	if errors.Is(err, instance.ErrNotRunning) {
		fmt.Println("not running")
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s\n", reply)
}
