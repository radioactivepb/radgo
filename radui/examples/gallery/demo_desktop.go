package main

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/effect"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/dock"
	"git.radon.win/radon/radgo/radui/widget/effectview"
	"git.radon.win/radon/radgo/radui/widget/emojipicker"
	"git.radon.win/radon/radgo/radui/widget/inspect"
	"git.radon.win/radon/radgo/radui/widget/terminal"
	"git.radon.win/radon/radgo/radui/widget/videoview"
)

func demoDesk(g *gallery) widget.Widget {
	desk := widget.NewDesk()
	n := 0
	open := func() {
		n++
		text := widget.NewTextArea()
		text.Label = fmt.Sprintf("Text of note %d", n)
		w := desk.Open(fmt.Sprintf("Note %d", n), text)
		w.OnClosed = func() { g.say("Closed " + w.Title()) }
	}
	open()
	open()
	add := widget.NewButton("New window", open)
	add.AlignSelf = widget.AlignStart
	desk.MinH, desk.MaxH = 320, 320
	return widget.Column(add, desk)
}

func demoDock(g *gallery) widget.Widget {
	editor := widget.NewTextArea()
	editor.Label = "Editor"
	panels := []*dock.Panel{
		{ID: "files", Title: "Files", Content: widget.NewList(20, func(i int) string {
			return fmt.Sprintf("file%d.go", i+1)
		})},
		{ID: "outline", Title: "Outline", Content: widget.NewLabel("func main")},
		{ID: "help", Title: "Help", Content: widget.NewParagraph("Drag this tab.")},
	}
	layout := dock.Layout{Root: dock.Node{Axis: widget.Horizontal, Children: []dock.Node{
		{Panels: []string{"files"}, Size: 150},
		{Center: true, Fill: true},
		{Panels: []string{"outline", "help"}, Size: 150},
	}}}
	d := dock.New(panels, layout, &dock.Options{
		Center:   editor,
		Floating: dock.FloatNone, // keep panels in this window
		AutoHide: true,
	})
	d.MinH, d.MaxH = 280, 280
	return d
}

func demoTerminal(g *gallery) widget.Widget {
	out := terminal.NewOutput(nil)
	out.WriteString("$ go test ./...\n")
	out.WriteString("ok  \tdemo/widget\t0.41s\n")
	out.WriteString("\x1b[31mFAIL\x1b[0m\tdemo/dock\t0.08s\n")
	out.WriteString("\x1b[1;32mBold green\x1b[0m and \x1b[4munderlined\x1b[0m\n")
	out.Label = "Test output"
	out.MinH, out.MaxH = 110, 110
	return out
}

func demoTerminalView(g *gallery) widget.Widget {
	view := terminal.NewView(nil)
	view.OnExit = func(err error) { g.say("The shell has ended") }
	view.Label = "Shell"
	view.MinH, view.MaxH = 220, 220

	start := widget.NewButton("Start a shell", nil)
	start.OnClick = func() {
		shell := os.Getenv("SHELL")
		if runtime.GOOS == "windows" {
			shell = "cmd.exe"
		} else if shell == "" {
			shell = "/bin/sh"
		}
		if err := view.Start(exec.Command(shell)); err != nil {
			g.say(err.Error())
			return
		}
		start.SetDisabled(true)
		view.Focus()
	}
	start.AlignSelf = widget.AlignStart
	return widget.Column(start, view)
}

func demoEmoji(g *gallery) widget.Widget {
	text := widget.NewTextField("Message")
	text.Label = "Message"
	text.Grow = 1
	picker := emojipicker.New(&emojipicker.Options{Columns: 8, Rows: 5})
	picker.OnPick = func(p emojipicker.Pick) {
		text.SetText(text.Text() + p.Emoji.String())
	}
	picker.AlignSelf = widget.AlignStart
	// ShowFor opens a picker at the field's caret and inserts the pick.
	popup := emojipicker.New(nil)
	button := widget.NewButton("In a popover", func() { popup.ShowFor(text) })
	return widget.Column(widget.Row(text, button), picker)
}

func demoDrawing(g *gallery) widget.Widget {
	clock := widget.NewDrawing(160, 160, func(p *widget.Painter, r gfx.Rect) {
		cx, cy := r.W/2, r.H/2
		radius := min(cx, cy) - 4
		p.FillCircle(cx, cy, radius, p.Theme.Field)
		for hour := range 12 {
			a := float64(hour) * math.Pi / 6
			p.FillCircle(cx+math.Sin(a)*(radius-10), cy-math.Cos(a)*(radius-10), 3, p.Theme.TextMuted)
		}
		p.Line(cx, cy, cx, cy-radius*0.7, 3, p.Theme.Text)
		p.Line(cx, cy, cx+radius*0.5, cy, 5, p.Theme.Accent)
	})
	clock.Label = "A clock at three"
	clock.AlignSelf = widget.AlignStart
	return clock
}

func demoEffect(g *gallery) widget.Widget {
	waves, err := effect.New(effect.Layer{Source: `
		void mainImage(out vec4 color, in vec2 pos) {
			vec2 uv = pos / iResolution.xy;
			color = vec4(0.5 + 0.5*cos(iTime + uv.xyx*3.0 + vec3(0, 2, 4)), 1.0);
		}`, Scale: 0.5})
	if err != nil {
		return widget.NewParagraph(err.Error())
	}
	view := effectview.New(waves)
	view.Label = "Moving colours"
	view.MinH, view.MaxH = 140, 140
	return view
}

func demoVideo(g *gallery) widget.Widget {
	// With a player.Player as the source the view shows a film. A
	// program with pictures of its own passes them to Show.
	view := videoview.New(nil)
	view.Label = "Pictures made by the program"
	view.MinH, view.MaxH = 160, 160

	var pictures [3]*gfx.Surface // used in turn
	n := 0
	next := widget.NewButton("Show the next picture", func() {
		s := gfx.NewSurface(320, 180)
		for x := range 320 {
			shade := uint8((x + n*40) % 256)
			s.FillRect(gfx.Rect{X: float64(x), W: 1, H: 180}, gfx.RGB(shade, 90, 255-shade))
		}
		pictures[n%3] = s
		view.Show(pictures[n%3])
		n++
	})
	next.AlignSelf = widget.AlignStart
	return widget.Column(view, next)
}

func demoInspector(g *gallery) widget.Widget {
	var overlay *inspect.Inspector
	toggle := widget.NewButton("Show or hide the inspector", func() {
		if overlay == nil {
			overlay = inspect.Attach(g.root, nil) // also Ctrl+Shift+I
		}
		overlay.Toggle()
	})
	toggle.AlignSelf = widget.AlignStart
	return toggle
}
