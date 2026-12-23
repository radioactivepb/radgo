package window_test

import (
	"log"

	"git.radon.win/radon/radgo/radui/window"
)

// messageArrived is the event a chat app's network goroutine posts with
// App.Post when a message comes in.
type messageArrived struct{ w *window.Window }

func (m messageArrived) Target() *window.Window { return m.w }

// A chat window that asks for attention when a message arrives while
// the user works in another app.
func ExampleWindow_RequestAttention() {
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "Chat", AppID: "org.example.Chat"})
	if err != nil {
		log.Fatal(err)
	}
	focused := false
	for app.Running() {
		for ev := range app.Poll() {
			switch e := ev.(type) {
			case window.FocusEvent:
				focused = e.Focused
			case messageArrived:
				if !focused {
					w.RequestAttention()
				}
			}
		}
	}
}
