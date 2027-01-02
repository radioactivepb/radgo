package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

func demoTextFields(g *gallery) widget.Widget {
	name := widget.NewTextField("Your name")
	name.OnSubmit = func(s string) { g.say("Hello, " + s) }

	mail := widget.NewTextField("you@example.com")
	mail.SetText("not an address")
	mail.Validate = func(s string) error {
		if !strings.Contains(s, "@") {
			return errors.New("An address has an @ in it")
		}
		return nil
	}
	mail.Check() // Enter and leaving the field check it too
	return widget.Form("Name", name, "Email", mail)
}

func demoPasswordSearch(g *gallery) widget.Widget {
	password := widget.NewPasswordField("Password")
	search := widget.NewSearchField("Search", func(text string) { g.say("Search for " + text) })
	return widget.Column(password, search)
}

func demoTextArea(g *gallery) widget.Widget {
	area := widget.NewTextArea()
	area.SetText("Several lines of text.\nEnter starts a new one.")
	area.OnChange = func(s string) { g.say(fmt.Sprintf("%d characters", len([]rune(s)))) }
	area.Label = "Notes"
	area.MinH, area.MaxH = 90, 90
	return area
}

func demoSpinCombo(g *gallery) widget.Widget {
	copies := widget.NewSpinBox(1, 99, 1, 1, func(v float64) { g.say(fmt.Sprintf("%v copies", v)) })
	font := widget.NewComboBox([]string{"Monospace", "Sans", "Serif"}, func(s string) { g.say("Font: " + s) })
	return widget.Form("Copies", copies, "Font", font)
}

func demoChecks(g *gallery) widget.Widget {
	wrap := widget.NewCheckbox("Wrap long lines", func(on bool) { g.say(fmt.Sprint("Wrap: ", on)) })
	wrap.SetChecked(true)
	some := widget.NewCheckbox("All files", nil)
	some.SetState(widget.CheckMixed) // some of the files are chosen
	wifi := widget.NewSwitch("Wi-Fi", func(on bool) { g.say(fmt.Sprint("Wi-Fi: ", on)) })
	wifi.SetOn(true)
	return widget.Column(wrap, some, wifi)
}

func demoRadio(g *gallery) widget.Widget {
	sizes := []string{"Small", "Medium", "Large"}
	group := widget.NewRadioGroup(func(i int) { g.say(sizes[i]) })
	radios := widget.Row()
	for _, s := range sizes {
		radios.Add(group.NewRadio(s))
	}
	group.Select(1)
	views := widget.NewSegmentedControl(func(i int) { g.say(fmt.Sprint("View ", i+1)) },
		"List", "Grid", "Columns")
	views.Label = "View"
	return widget.Column(radios, views)
}

func demoDropdowns(g *gallery) widget.Widget {
	colours := []string{"Red", "Green", "Blue"}
	plain := widget.NewDropdown(colours, 0, func(i int) { g.say(colours[i]) })

	empty := widget.NewDropdown(colours, -1, nil)
	empty.Placeholder = "Pick a colour"

	// Values of any comparable type, each with the text to show.
	wait := widget.NewDropdownOf([]widget.Choice[time.Duration]{
		{Value: time.Minute, Label: "One minute"},
		{Value: time.Hour, Label: "One hour"},
	}, time.Minute, func(d time.Duration) { g.say("Wait " + d.String()) })
	return widget.Form("Colour", plain, "Second colour", empty, "Timeout", wait)
}

func demoSliders(g *gallery) widget.Widget {
	level := widget.NewSlider(0, 100, 40, func(v float64) { g.say(fmt.Sprintf("Level %.0f", v)) })
	level.Label = "Level"
	balance := widget.NewSlider(-1, 1, 0, func(v float64) { g.say(fmt.Sprintf("Balance %.2f", v)) })
	balance.Label = "Balance"
	tall := widget.NewSlider(0, 10, 7, nil)
	tall.Axis = widget.Vertical
	tall.Label = "Height"
	tall.MinH = 120

	flat := widget.Column(level, balance)
	flat.Grow = 1
	return widget.Row(flat, tall)
}

func demoProgress(g *gallery) widget.Widget {
	known := widget.NewProgressBar(0.4)
	known.ShowPercent = true
	known.Label = "Copying"
	unknown := widget.NewProgressBar(-1) // length not known
	unknown.Label = "Connecting"
	spin := widget.NewSpinner()
	stop := widget.NewButton("Stop the spinner", func() { spin.SetRunning(!spin.Running()) })
	return widget.Column(known, unknown, widget.Row(spin, stop))
}

func demoMedia(g *gallery) widget.Widget {
	seek := widget.NewSeekBar(3*time.Minute, func(at time.Duration) { g.say("Seek to " + at.String()) })
	seek.SetPosition(50 * time.Second)
	seek.SetBuffered(0, 100*time.Second)
	controls := widget.NewTransportControls(func(play bool) { g.say(fmt.Sprint("Play: ", play)) })
	volume := widget.NewVolumeControl(0.7, func(v float64, muted bool) {
		g.say(fmt.Sprintf("Volume %.0f%%, muted %v", v*100, muted))
	})
	return widget.Column(seek, widget.Row(controls, widget.NewSpacer(), volume))
}

func demoDateField(g *gallery) widget.Widget {
	due := widget.NewDateField(time.Now().AddDate(0, 0, 7), func(day time.Time) {
		if day.IsZero() { // emptied, or not a day that counts
			g.say("No due date")
			return
		}
		g.say("Due " + day.Format("January 2, 2006"))
	})
	due.Validate = func(day time.Time) error {
		if day.Weekday() == time.Sunday {
			return errors.New("Nothing is due on a Sunday")
		}
		return nil
	}
	return widget.Form("Due date", due)
}

func demoCalendar(g *gallery) widget.Widget {
	picked := func(day time.Time) { g.say(day.Format("Monday, January 2")) }
	month := widget.NewCalendar(time.Now(), picked)
	button := widget.NewDatePicker(time.Now(), picked)
	button.Label = "Date"
	button.AlignSelf = widget.AlignStart
	return widget.Row(month, button)
}

func demoTime(g *gallery) widget.Widget {
	at := widget.NewTimePicker(time.Now(), func(t time.Time) { g.say(t.Format("15:04")) })
	return widget.Form("Alarm", at)
}

func demoColour(g *gallery) widget.Widget {
	button := widget.NewColorButton(gfx.RGB(38, 112, 222), func(c gfx.Color) {
		g.say(fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B))
	})
	button.AlignSelf = widget.AlignStart
	picker := widget.NewColorPicker(gfx.RGB(60, 170, 80), nil)
	picker.AlignSelf = widget.AlignStart
	return widget.Row(button, picker)
}

func demoForm(g *gallery) widget.Widget {
	name := widget.NewTextField("")
	name.Validate = func(s string) error {
		if s == "" {
			return errors.New("A name is needed")
		}
		return nil
	}
	age := widget.NewSpinBox(0, 130, 30, 1, nil)
	news := widget.NewCheckbox("Send me news", nil)
	form := widget.Form(
		"Name", name, widget.Help("As it should appear on the badge."),
		"Age", age,
		"", news,
	)
	send := widget.NewPrimaryButton("Send", func() {
		if widget.ValidateAll(form) == nil {
			g.say("Sent")
		}
	})
	send.AlignSelf = widget.AlignStart
	return widget.Column(form, send)
}

func demoValues(g *gallery) widget.Widget {
	volume := widget.NewValue(0.3)
	slider := widget.NewSlider(0, 1, 0, nil)
	slider.Label = "Volume"
	slider.BindValue(volume)
	bar := widget.NewProgressBar(0)
	bar.Label = "The same volume"
	volume.Subscribe(bar.SetValue)
	bar.SetValue(volume.Get())

	// A Value made from others follows them.
	loud := widget.NewLabel("")
	show := func(v float64) {
		loud.SetText(fmt.Sprintf("Volume %.0f%%", v*100))
	}
	volume.Subscribe(show)
	show(volume.Get())

	// A slice can't be compared with ==, so say how.
	tags := widget.NewValueFunc([]string{"go"}, slices.Equal[[]string])
	list := widget.NewLabel("Tags: go")
	tags.Subscribe(func(t []string) { list.SetText("Tags: " + strings.Join(t, ", ")) })
	add := widget.NewButton("Add a tag", func() {
		tags.Set(append(slices.Clone(tags.Get()), "ui"))
	})
	add.AlignSelf = widget.AlignStart
	return widget.Column(slider, bar, loud, list, add)
}
