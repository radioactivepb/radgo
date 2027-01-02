package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
)

func demoButtons(g *gallery) widget.Widget {
	primary := widget.NewPrimaryButton("Save", func() { g.say("Saved") })
	normal := widget.NewButton("Cancel", func() { g.say("Cancelled") })
	danger := widget.NewButton("Delete", func() { g.say("Deleted") })
	danger.Kind = widget.ButtonDanger
	off := widget.NewButton("Disabled", nil)
	off.SetDisabled(true)

	row := widget.Row(primary, normal, danger, off)
	row.Wrap = true
	return row
}

func demoIconButtons(g *gallery) widget.Widget {
	add := widget.NewIconButton(icon.Add, "Add", func() { g.say("Add") })
	remove := widget.NewIconButton(icon.Delete, "Delete", func() { g.say("Delete") })
	search := widget.NewButton("Search", func() { g.say("Search") })
	search.Icon = icon.Search
	return widget.Row(add, remove, search)
}

func demoMenuButtons(g *gallery) widget.Widget {
	export := widget.NewMenuButton("Export as",
		&widget.MenuItem{Label: "PDF", Action: func() { g.say("Export as PDF") }},
		&widget.MenuItem{Label: "PNG", Action: func() { g.say("Export as PNG") }},
	)
	run := widget.NewSplitButton("Run", func() { g.say("Run") },
		&widget.MenuItem{Label: "Run tests", Action: func() { g.say("Run tests") }},
		&widget.MenuItem{Label: "Run with race detector", Action: func() { g.say("Race") }},
	)
	return widget.Row(export, run)
}

func demoChips(g *gallery) widget.Widget {
	var chips []widget.Widget
	for _, name := range []string{"Go", "Rust", "Zig"} {
		c := widget.NewChip(name)
		c.Selectable = true
		c.OnSelect = func(on bool) { g.say(name + " " + map[bool]string{true: "on", false: "off"}[on]) }
		chips = append(chips, c)
	}
	tag := widget.NewChip("release-1.5")
	tag.Icon = icon.Tag
	tag.OnRemove = func() { g.say("Removed the tag") }
	return widget.Row(append(chips, tag)...)
}

func demoToolbar(g *gallery) widget.Widget {
	button := func(ic widget.Icon, name string) *widget.Button {
		return widget.NewIconButton(ic, name, func() { g.say(name) })
	}
	bar := widget.NewToolbar(
		button(icon.Add, "New"),
		button(icon.Save, "Save"),
		widget.NewSeparator(),
		button(icon.Undo, "Undo"),
		button(icon.Redo, "Redo"),
		widget.NewSpacer(),
		button(icon.Settings, "Settings"),
	)
	bar.SetOverflow(true) // what doesn't fit goes into a menu
	return bar
}

func demoActions(g *gallery) widget.Widget {
	save := widget.NewAction("save", "Save", func() { g.say("Saved") })
	save.SetIcon(icon.Save)
	enabled := widget.NewCheckbox("Saving is possible", save.SetEnabled)
	enabled.SetChecked(true)

	menu := widget.NewMenuButton("File", save.MenuItem())
	return widget.Row(save.Button(), save.ToolButton(), menu, enabled)
}

func demoLabels(g *gallery) widget.Widget {
	muted := widget.NewLabel("Muted, for what matters less.")
	muted.Muted = true
	return widget.Column(
		widget.NewHeading("A heading"),
		widget.NewLabel("A label is one line."),
		muted,
		widget.NewParagraph("A paragraph wraps to the width it is given, however long the text is, so it suits explanations that would not fit on one line of a window."),
	)
}

func demoRichText(g *gallery) widget.Widget {
	text := widget.NewRichText(
		widget.Span{Text: "Spans can be "},
		widget.Span{Text: "bold", Style: widget.Bold},
		widget.Span{Text: ", "},
		widget.Span{Text: "italic", Style: widget.Italic},
		widget.Span{Text: ", "},
		widget.Span{Text: "monospace", Style: widget.Mono},
		widget.Span{Text: " or larger", Scale: 1.3},
		widget.Span{Text: ", and hold "},
		widget.Link("a link", "https://example.com"),
		widget.Span{Text: "."},
	)
	text.Selectable = true
	text.OnLink = func(target any) { g.say("Link: " + target.(string)) }
	return text
}

func demoIcons(g *gallery) widget.Widget {
	var icons []widget.Widget
	for _, name := range icon.Names() {
		ic, _ := icon.Lookup(name)
		v := widget.NewIconView(ic, 20)
		v.Tooltip, v.Label = name, name
		icons = append(icons, v)
	}
	row := widget.Row(icons...)
	row.Wrap = true
	row.Gap = 14
	return row
}

func demoImages(g *gallery) widget.Widget {
	// Any image.Image will do: a decoded PNG, or one made here.
	checks := func(size int, on color.RGBA) image.Image {
		img := image.NewRGBA(image.Rect(0, 0, size, size))
		for y := range size {
			for x := range size {
				if (x/8+y/8)%2 == 0 {
					img.SetRGBA(x, y, on)
				}
			}
		}
		return img
	}
	plain := widget.NewImage(checks(64, color.RGBA{38, 112, 222, 255}))
	plain.Label = "Blue squares"

	// An ImageCache reads and decodes off the UI goroutine. A source is
	// a file's name, or what Open makes of it: here a PNG in memory.
	cache := widget.NewImageCache(&widget.ImageCacheOptions{
		Open: func(ctx context.Context, src any) (io.ReadCloser, error) {
			var file bytes.Buffer
			err := png.Encode(&file, checks(64, color.RGBA{60, 170, 80, 255}))
			return io.NopCloser(&file), err
		},
	})
	later := widget.NewAsyncImage("green")
	later.Cache = cache
	later.Label = "Green squares"
	later.MinW, later.MinH = 64, 64
	return widget.Row(plain, later)
}

func demoAvatars(g *gallery) widget.Widget {
	var row []widget.Widget
	for _, name := range []string{"Ada Lovelace", "Grace Hopper", "Alan Turing"} {
		row = append(row, widget.NewAvatar(name))
	}
	return widget.Row(row...)
}

func demoZoomView(g *gallery) widget.Widget {
	// SetImage shows a picture; SetCanvas draws at any zoom.
	view := widget.NewZoomView()
	view.SetCanvas(widget.Size{W: 400, H: 240}, func(p *widget.Painter, visible gfx.Rect) {
		for x := 20.0; x < 400; x += 40 {
			for y := 20.0; y < 240; y += 40 {
				p.FillCircle(x, y, 12, p.Theme.Accent)
			}
		}
	})
	view.WheelZooms = true
	view.Label = "Dots"
	view.MinH, view.MaxH = 200, 200
	return view
}
