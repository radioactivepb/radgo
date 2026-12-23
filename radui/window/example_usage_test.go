package window_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radui/window"
)

// Mods is a bit set; Has is true only when every given modifier is down.
func ExampleMods_Has() {
	m := window.ModCtrl | window.ModShift
	fmt.Println(m.Has(window.ModCtrl))
	fmt.Println(m.Has(window.ModCtrl | window.ModAlt))
	// Output:
	// true
	// false
}

// loaded is an app-defined event.
type loaded struct{ name string }

func (loaded) Target() *window.Window { return nil }

// Post is the one App method that any goroutine may call. Use it to hand
// the result of background work to the event loop, as an event of the
// app's own type.
func ExampleApp_Post() {
	app := window.NewApp()
	defer app.Close()
	go func() {
		time.Sleep(time.Second) // slow work off the UI goroutine
		app.Post(loaded{"data.txt"})
	}()
	for app.Running() {
		for ev := range app.Poll() {
			if l, ok := ev.(loaded); ok {
				fmt.Println("loaded", l.name)
			}
		}
	}
}
