package window_test

import (
	"errors"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radui/window"
)

// A drawing canvas that takes the pen's pressure and handles touch and
// pinches itself, so it turns off the pointer emulation.
func ExampleTouchEvent() {
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "Canvas", NoTouchEmulation: true})
	if err != nil {
		log.Fatal(err)
	}
	if err := app.TouchInput(); errors.Is(err, window.ErrUnsupported) {
		fmt.Println("no touch or pen events here (X11): the mouse pointer only")
	}
	zoom := 1.0
	for !w.Closed() {
		for ev := range app.Poll() {
			switch e := ev.(type) {
			case window.CloseEvent:
				e.Window.Close()
			case window.TouchEvent:
				fmt.Printf("finger %d: %v at %.0f,%.0f\n", e.ID, e.Kind, e.X, e.Y)
			case window.PenEvent:
				if e.Kind == window.PenMove && e.Pressure > 0 {
					fmt.Printf("ink at %.0f,%.0f, width %.1f, eraser %v\n", e.X, e.Y, 1+4*e.Pressure, e.Eraser)
				}
			case window.GestureEvent:
				switch e.Kind {
				case window.GesturePinchBegin:
					zoom = 1
				case window.GesturePinchUpdate:
					fmt.Printf("zoom %.2f, turned %.0f degrees\n", zoom*e.Scale, e.Rotation)
				}
			}
		}
	}
}
