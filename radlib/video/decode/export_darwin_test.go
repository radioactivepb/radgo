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

// FailNext makes the picture of the next packet come back with status, as the
// session would say it.
func FailNext(d *Decoder, status int32) {
	v := d.b.(*videoToolbox)
	b := v.core.box
	b.mu.Lock()
	n := b.next + uint64(len(v.pending))
	b.mu.Unlock()
	b.put(n, result{status: status})
}
