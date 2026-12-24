// Command static is built by TestStatic: an app whose windows the graphics
// card draws stays one static file.
package main

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	o := widget.AppOptions{Window: window.Options{Renderer: gpu.New(gpu.Options{})}}
	fmt.Println(o.Window.Renderer.WindowRenderer() != nil)
}
