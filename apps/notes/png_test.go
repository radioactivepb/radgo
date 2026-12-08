package main

import (
	"image"
	"image/png"
	"io"
)

func pngEncode(w io.Writer, m image.Image) { png.Encode(w, m) }
