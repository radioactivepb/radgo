package gpu_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// Give the window a Renderer and the graphics card draws it. Nothing else
// changes, and there is no fallback to write: where the card can't be used
// the CPU renderer draws, and RendererInfo says why.
func Example() {
	card := gpu.New(nil) // opens nothing yet and can't fail
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Hello", Width: 400, Height: 200, Renderer: card},
	}, func(r *widget.Root) widget.Widget {
		which := widget.NewLabel("")
		ask := widget.NewButton("What draws this window?", func() {
			switch info := r.Window().RendererInfo(); {
			case info.GPU:
				which.SetText("The graphics card: " + info.Card)
			case info.Err != nil:
				which.SetText(fmt.Sprintf("The processor: %v", info.Err))
			default:
				which.SetText("The processor, while the card is being readied")
			}
		})
		return widget.Column(ask, which)
	})
	if err != nil {
		log.Fatal(err) // no display, or an unsupported platform
	}
}

// All windows that are to use the card share one Renderer, since each
// Renderer opens the card for itself. CacheBytes limits the card memory
// kept for pictures; here 128 MiB instead of the default 256.
func ExampleNew() {
	card := gpu.New(&gpu.Options{CacheBytes: 128 << 20})
	app := window.NewApp()
	defer app.Close()
	theme, err := widget.NewTheme(widget.Light)
	if err != nil {
		log.Fatal(err)
	}
	var roots []*widget.Root
	for _, title := range []string{"One", "Two"} {
		w, err := app.NewWindow(window.Options{Title: title, Width: 400, Height: 300, Renderer: card})
		if err != nil {
			log.Fatal(err) // no display, or an unsupported platform
		}
		r := widget.NewRoot(w, theme)
		r.SetContent(widget.NewLabel(title))
		roots = append(roots, r)
	}
	if err := widget.Run(app, roots...); err != nil {
		log.Fatal(err)
	}
}
