// Package video has the frames that video decoders give out, and draws them.
//
// A Frame keeps the picture as it is coded, in planes of luma and chroma.
// Turning it into red, green and blue is left to Draw: on a canvas of the
// graphics card (radui/gfx/gpu) the card does that while it scales the
// picture, elsewhere the CPU does.
//
// HDR video (PQ and HLG) and BT.2020 colours are fitted into what a screen
// for sRGB shows. Only a window with radui/gfx/gpu can show HDR as it is, where
// the screen can.
//
// Interlaced video, as of television and DVDs, has two pictures in each frame:
// Frame.Interlaced says so, and Draw shows one of them without combs at moving
// edges. Frame.Split makes two frames of one, for twice as many pictures a
// second. Package media/player does.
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
// Experimental: new in 1.3.
package video
