package widget_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radui-go/v2/widget"
)

// A time picker follows the locale's clock: "9:30 AM" in en-US,
// "09:30" in de-DE. It keeps the date it was given and changes only the
// time of day.
func ExampleNewTimePicker() {
	start := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	p := widget.NewTimePicker(start, func(t time.Time) {
		fmt.Println("starts at", t.Format(time.Kitchen)) // the user's changes only
	})
	p.Label = "Start"
	p.Locale = "de-DE"
	fmt.Println(p.Text())
	// Output: 09:30
}

// BindTime keeps a picker and a Value in step. Use time.Time.Equal as
// the Value's equality.
func ExampleTimePicker_BindTime() {
	v := widget.NewValueFunc(time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC), time.Time.Equal)
	p := widget.NewTimePicker(time.Time{}, nil)
	p.Locale = "en-US"
	unbind := p.BindTime(v)
	defer unbind()
	fmt.Println(p.Time().Hour())
	// Output: 18
}
