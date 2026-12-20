//go:build linux

package wayland

import (
	"errors"
	"fmt"
	"image"
	"math"

	"git.radon.win/radon/radgo/radlib/sys/memfd"
)

// ShmImage is a still image in a wl_shm buffer of its own, in
// ARGB8888. Use it for pictures the compositor reads but the app does
// not redraw: cursor images (Pointer.SetCursorImage) and toplevel icons
// (xdg-toplevel-icon buffers).
type ShmImage struct {
	// Buffer is the wl_buffer holding the pixels.
	Buffer *Buffer
	// Width and Height are the size in buffer pixels.
	Width, Height int

	destroyed bool
}

// NewShmImage copies img into a new shared-memory buffer. img's pixels
// are premultiplied by alpha, as image.RGBA's are and wl_shm's ARGB8888
// expects. It fails for an empty image, one over 2 GiB of pixels, or an
// image whose Pix is too short for its Rect and Stride.
//
// The app keeps no file descriptor or mapping: the memory is closed on
// the client side once the pool is sent, and the compositor frees it
// when the buffer is destroyed.
//
// It must be called on the goroutine that dispatches, since it adds
// objects to the connection's object map.
func NewShmImage(shm *Shm, img *image.RGBA) (*ShmImage, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("wayland: empty image")
	}
	// w*4*h must fit in an int32 (the pool size); checked by division so
	// that it cannot overflow a 32-bit int.
	if w > math.MaxInt32/4/h {
		return nil, fmt.Errorf("wayland: image %dx%d too large for a shm buffer", w, h)
	}
	stride := w * 4
	size := stride * h
	// The last row must lie inside Pix. In int64, since a malformed
	// Stride could overflow int on 32-bit systems.
	if img.Stride < stride || int64(h-1)*int64(img.Stride)+int64(stride) > int64(len(img.Pix)) {
		return nil, fmt.Errorf("wayland: image %dx%d has Pix of %d bytes with stride %d", w, h, len(img.Pix), img.Stride)
	}
	f, err := memfd.Create("radui-image", size)
	if err != nil {
		return nil, fmt.Errorf("wayland: %w", err)
	}
	for y := 0; y < h; y++ {
		src := img.Pix[y*img.Stride:][:stride]
		dst := f.Data[y*stride:][:stride]
		for x := 0; x < stride; x += 4 {
			// ARGB in a little-endian word: bytes B, G, R, A.
			dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x+2], src[x+1], src[x], src[x+3]
		}
	}
	pool, err := shm.CreatePool(f.FD, int32(size))
	// create_pool went out with sendmsg, which gave the compositor its
	// own copy of the fd; ours and the mapping are no longer needed.
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	buf, err := pool.CreateBuffer(0, int32(w), int32(h), int32(stride), FormatARGB8888)
	if err != nil {
		return nil, err
	}
	// The buffer keeps the pool's memory alive in the compositor.
	if err := pool.Destroy(); err != nil {
		return nil, err
	}
	return &ShmImage{Buffer: buf, Width: w, Height: h}, nil
}

// Destroy destroys the buffer; the compositor then frees the memory. A
// surface that still shows the buffer keeps what the compositor already
// copied, if anything; destroy an image only once nothing shows it.
// Calls after the first do nothing and return nil. It must be called on
// the goroutine that dispatches, since it changes the object map.
func (s *ShmImage) Destroy() error {
	if s.destroyed {
		return nil
	}
	s.destroyed = true
	return s.Buffer.Destroy()
}

// SetCursorImage shows img as the pointer's cursor, using s, a surface
// kept only for the cursor. scale is the image's buffer scale (2 for an
// image drawn for a scale-2 output); hot is the hotspot in image pixels,
// such as an XCursor image's, and is divided by scale. serial is the
// serial of the latest pointer enter. It sets the buffer scale (on
// wl_surface v3 and later), attaches, damages and commits s, then calls
// SetCursor.
//
// It returns an error, and sends nothing, when the image's width or
// height is not a multiple of scale (on wl_surface v3 and later), since
// the compositor would treat that as a protocol error.
//
// To animate a cursor, call it again with the next frame's image; keep
// each image until the next one is shown.
//
// With an XCursor theme (radlib-go image/xcursor), for an output of
// integer scale n:
//
//	name, size := xcursor.DefaultTheme()
//	f, err := (&xcursor.Theme{Name: name}).Load("left_ptr")
//	if err != nil {
//		return err
//	}
//	frame := f.Best(size * n)[0]
//	img, err := wayland.NewShmImage(shm, frame.RGBA)
//	if err != nil {
//		return err
//	}
//	err = pointer.SetCursorImage(enterSerial, cursorSurface, img, int32(n), frame.Hotspot)
func (p *Pointer) SetCursorImage(serial uint32, s *Surface, img *ShmImage, scale int32, hot image.Point) error {
	if scale < 1 {
		scale = 1
	}
	if s.Version() < 3 {
		scale = 1 // no set_buffer_scale: the compositor shows the image at scale 1
	}
	if img.Width%int(scale) != 0 || img.Height%int(scale) != 0 {
		// The compositor would end the connection with invalid_size.
		return fmt.Errorf("wayland: cursor image %dx%d is not a multiple of scale %d", img.Width, img.Height, scale)
	}
	if s.Version() >= 3 {
		if err := s.SetBufferScale(scale); err != nil {
			return err
		}
	}
	if err := s.Attach(img.Buffer, 0, 0); err != nil {
		return err
	}
	var err error
	if s.Version() >= 4 {
		err = s.DamageBuffer(0, 0, int32(img.Width), int32(img.Height))
	} else {
		err = s.Damage(0, 0, int32(img.Width)/scale, int32(img.Height)/scale)
	}
	if err != nil {
		return err
	}
	if err := s.Commit(); err != nil {
		return err
	}
	return p.SetCursor(serial, s, int32(hot.X)/scale, int32(hot.Y)/scale)
}
