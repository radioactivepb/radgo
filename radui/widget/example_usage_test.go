package widget_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// A form built from the common input widgets. Setters do not call the
// change callbacks; only the user does.
func ExampleNewCheckbox() {
	notify := widget.NewCheckbox("Notify me", func(on bool) {})
	volume := widget.NewSlider(0, 100, 150, nil) // clamped to the range
	notify.SetChecked(true)
	volume.SetValue(40)
	_ = widget.Column(notify, volume).WithGap(8)
	fmt.Println(notify.Checked(), volume.Value())
	// Output: true 40
}

// A list of rows supplied by index, so no data is copied into the widget.
func ExampleNewList() {
	names := []string{"Ada", "Grace", "Linus"}
	list := widget.NewList(len(names), func(i int) string { return names[i] })
	fmt.Println(list.SelectedIndex())
	// Output: -1
}

// A table with two columns; cell supplies the text for each row.
func ExampleNewTable() {
	rows := [][2]string{{"Ada", "1815"}, {"Grace", "1906"}}
	t := widget.NewTable([]widget.TableColumn{
		{Title: "Name"}, {Title: "Born", Width: 80},
	}, len(rows), func(row, col int) string { return rows[row][col] })
	t.SetSortColumn(0, true)
	_ = widget.Column(widget.Grow(t, 1))
}

// A month calendar that reports the chosen day.
func ExampleNewCalendar() {
	day := time.Date(2025, time.March, 14, 0, 0, 0, 0, time.UTC)
	cal := widget.NewCalendar(day, func(d time.Time) {})
	fmt.Println(cal.Selected().Format("2006-01-02"))
	// Output: 2025-03-14
}

// The window buttons follow the desktop. One line gives them another side,
// other buttons, or the same look everywhere but on macOS.
func ExampleTitleBar_buttons() {
	bar := widget.NewTitleBar(widget.NewLabel("Notes"))

	// Always at the left: close, minimize, maximize.
	bar.ButtonSide = widget.ButtonsAtStart

	// Always at the right: minimize, maximize, close.
	bar.ButtonSide = widget.ButtonsAtEnd

	// No maximize button. With ButtonSide set as well, as here, the bar
	// looks the same on every desktop.
	bar.Buttons = []window.TitleButton{window.TitleButtonMinimize, window.TitleButtonClose}

	fmt.Println(len(bar.Buttons), "buttons at the right")
	// Output: 2 buttons at the right
}
