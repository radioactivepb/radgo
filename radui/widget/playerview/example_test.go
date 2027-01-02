package playerview_test

import (
	"context"
	"log"

	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/playerview"
	"git.radon.win/radon/radgo/radui/window"
)

func Example() {
	p, err := player.OpenFile("film.mkv", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	err = widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Film", Width: 960, Height: 540, Renderer: gpu.New(nil)},
	}, func(r *widget.Root) widget.Widget {
		w := playerview.New(p)
		r.Post(func() { r.SetFocus(w) }) // for its keys
		p.Play()
		return w
	})
	if err != nil {
		log.Fatal(err)
	}
}
