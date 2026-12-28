package videoview_test

import (
	"context"
	"log"

	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/videoview"
	"git.radon.win/radon/radgo/radui/window"
)

func Example() {
	p, err := player.OpenFile("film.mkv", &player.Options{Name: "Films"})
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	err = widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Film", Width: 1280, Height: 720, Renderer: gpu.New(nil)},
	}, func(*widget.Root) widget.Widget {
		view := videoview.New(p)
		view.Label = "Film"
		view.OnPointer = func(e *widget.PointerEvent) bool {
			if e.Kind == widget.PointerDown && e.Button == window.ButtonLeft {
				p.Toggle()
				return true
			}
			return false
		}
		p.Play()
		return view
	})
	if err != nil {
		log.Fatal(err)
	}
}
