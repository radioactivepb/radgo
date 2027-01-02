// Command gallery shows every widget of RadUI: pages at the side, each
// widget with its variants, and under each the code that makes it. The
// switches at the top change the theme, the size and the direction of
// the whole program while it runs.
//
// Flags:
//
//	-page name   open on the page with this name, such as "Tables"
//	-gpu         draw with the graphics card, where that works
//
// The code shown is the code that runs: the demo_*.go files are built
// into the program, which prints each demo's own function body. To add a
// widget, write a function and list it on a page in pages.go.
package main

import (
	"context"
	"flag"
	"log"

	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

const appName = "RadUI gallery"

func main() {
	start := flag.String("page", "", "open on the page with this name")
	useCard := flag.Bool("gpu", false, "draw with the graphics card, where that works")
	flag.Parse()
	var card *gpu.Renderer // nil: the CPU draws
	if *useCard {
		card = gpu.New(nil)
	}
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: appName, AppID: "win.radon.radui.gallery", Width: 980, Height: 700, MinWidth: 420, MinHeight: 360, Renderer: card})
	if err != nil {
		log.Fatal(err)
	}
	th, err := widget.NewTheme(widget.Light)
	if err != nil {
		log.Fatal(err)
	}
	root := widget.NewRoot(w, th)
	g := newGallery(root, th)
	root.SetContent(g.content)
	if *start != "" && !g.open(*start) {
		log.Fatalf("-page %q: no such page; the pages are %q", *start, g.titles())
	}
	acc := widget.StartAccess(context.Background(), app, &widget.AccessOptions{AppName: appName})
	err = widget.RunWith(context.Background(), app, &widget.RunOptions{Access: acc}, root)
	acc.Close()
	if err != nil {
		log.Fatal(err)
	}
}
