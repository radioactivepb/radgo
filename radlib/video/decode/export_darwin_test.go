package decode

import (
	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/video"
)

// HasSurface reports whether a frame's pixel buffer has an IOSurface.
func HasSurface(f *video.Frame) bool {
	b := pixelBuffer(f)
	return b != 0 && ffi.Call(vt.ioSurface, b) != 0
}

// Live returns the decompression sessions, pixel buffers of frames and
// inboxes that have not been given back.
func Live() (sessions, pictureBuffers, boxes int64) {
	inboxes.Range(func(any, any) bool { boxes++; return true })
	return liveSessions.Load(), livePictures.Load(), boxes
}
