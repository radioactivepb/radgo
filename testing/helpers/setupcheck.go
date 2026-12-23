//go:build ignore

// setupcheck builds a Windows setup program for a small radui program, to
// try radgo #75 by hand. It lives in the radgo checkout as
// testing/helpers/setupcheck.go and run it from the repo root:
//
//	go run testing/helpers/setupcheck.go -Dversion=1.0 setup
//	go run testing/helpers/setupcheck.go -Dversion=1.1 setup
//
// The setup programs are in dist.
package main

import (
	"image"
	"image/color"

	"git.radon.win/radon/radgo/radlib/app/build"
	"git.radon.win/radon/radgo/radlib/app/pack"
)

func main() {
	b := build.New(nil)
	b.App(&build.AppSpec{
		App: pack.App{
			ID: "win.radon.setupcheck", Name: "Setup & Check",
			Summary: "radgo test program, safe to remove", Developer: "radgo tests",
			Homepage: "https://git.radon.win/radon/radgo",
		},
		Main:    "./radui/examples/widgets",
		Targets: []build.Target{build.Host()},
		Icon: func(n int) image.Image {
			img := image.NewNRGBA(image.Rect(0, 0, n, n))
			for y := range n {
				for x := range n {
					img.Set(x, y, color.NRGBA{0xd0, uint8(255 * x / n), 0x40, 0xff})
				}
			}
			return img
		},
		WindowsInstaller: &build.WindowsInstallerOptions{Files: map[string]string{"licence.txt": "LICENSE"}},
	})
	b.Main()
}
