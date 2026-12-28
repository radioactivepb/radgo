// Package video has the frames that video decoders give out, and draws them.
//
// A Frame keeps the picture as it is coded, in planes of luma and chroma.
// Turning it into red, green and blue is left to Draw: on a canvas of the
// graphics card (radui/gfx/gpu) the card does that while it scales the
// picture, elsewhere the CPU does.
//
// HDR video (PQ and HLG) and BT.2020 colours are fitted into what a screen
// for sRGB shows.
//
// # Quick start
//
//	f, err := video.NewFrame(video.I420, 640, 360)
//	if err != nil { ... }
//	// fill f.Planes, or have a decoder do it
//	f.Draw(canvas, gfx.Rect{W: 1280, H: 720})
//	f.Release()
//
// # Status
//
// Experimental: new in 1.3; the way frames of a system decoder reach the
// graphics card without a copy is still to come.
package video
