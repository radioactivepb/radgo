// Command icons writes the Notes app icon as icon-SIZE.png files, drawn
// at each size so small ones stay crisp. The repository's build.go runs
// it before packaging:
//
//	go run ./apps/notes/internal/icons -out dist/icons
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image/png"
	"log"
	"os"
	"path/filepath"

	"git.radon.win/radon/radui-go/apps/notes/internal/brand"
)

// Sizes are the icon sizes written, in pixels: what Linux icon themes
// and macOS .icns files use.
var Sizes = []int{16, 32, 48, 64, 128, 256, 512, 1024}

func main() {
	out := flag.String("out", "icons", "output folder")
	flag.Parse()
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	for _, size := range Sizes {
		var b bytes.Buffer
		if err := png.Encode(&b, brand.Icon(size)); err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(*out, fmt.Sprintf("icon-%d.png", size)), b.Bytes(), 0o644); err != nil {
			log.Fatal(err)
		}
	}
}
