package widget

import (
	"bytes"
	"errors"
	"image"
	"math"
	"time"

	"git.radon.win/radon/radlib-go/v2/image/anim"
	"git.radon.win/radon/radlib-go/v2/image/apng"
	"git.radon.win/radon/radlib-go/v2/image/gifanim"
	"git.radon.win/radon/radlib-go/v2/image/webp"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// DefaultMaxAnimationBytes is the decoded size DecodeAnimation allows
// when AnimationOptions.MaxBytes is zero: 128 MiB, at 4 bytes per pixel.
const DefaultMaxAnimationBytes = 128 << 20

// ErrAnimationFormat is returned by DecodeAnimation for data that is not
// a GIF, PNG (APNG) or WebP file.
var ErrAnimationFormat = errors.New("widget: not a GIF, PNG or WebP image")

// AnimationOptions holds the limits of DecodeAnimation. The zero value
// (or a nil pointer) uses the defaults.
type AnimationOptions struct {
	// MaxBytes bounds the decoded bytes of all frames together, at 4
	// bytes per pixel, and the canvas size: the canvas may hold at most
	// MaxBytes/4 pixels. Zero means DefaultMaxAnimationBytes. An Image
	// showing the animation holds two more canvas-sized buffers (the
	// composited canvas and the surface it paints).
	MaxBytes int64
}

// DecodeAnimation decodes an animated GIF, APNG or WebP for
// Image.SetAnimation, using the decoders of radlib's image/gifanim,
// image/apng and image/webp. The format is told from the data. A still
// GIF, PNG or WebP decodes to an animation of one frame. Data past the
// limits fails with the decoder's ErrTooLarge; data of another format
// fails with ErrAnimationFormat.
//
// It does not touch the widget tree, so it may run on any goroutine
// (decode in the background, then call SetAnimation through Root.Post).
//
// Status: experimental (2.1). Tested with an offscreen Root only, not
// yet on a real desktop.
func DecodeAnimation(data []byte, opt *AnimationOptions) (*anim.Animation, error) {
	maxBytes := int64(DefaultMaxAnimationBytes)
	if opt != nil && opt.MaxBytes > 0 {
		maxBytes = opt.MaxBytes
	}
	maxPix := max(1, min(maxBytes/4, math.MaxInt32))
	var a *anim.Animation
	var err error
	switch {
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		d := gifanim.Decoder{MaxPixels: maxPix, MaxTotalBytes: maxBytes}
		a, _, err = d.DecodeAll(data)
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		d := apng.Decoder{MaxPixels: int(maxPix), MaxTotalBytes: maxBytes}
		a, _, err = d.DecodeAll(data)
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		d := webp.Decoder{MaxPixels: int(maxPix), MaxTotalBytes: maxBytes}
		a, _, err = d.DecodeAll(data)
	default:
		return nil, ErrAnimationFormat
	}
	if err != nil {
		return nil, err
	}
	if a == nil || len(a.Frames) == 0 || a.Width <= 0 || a.Height <= 0 {
		return nil, ErrAnimationFormat
	}
	return a, nil
}

// imageAnim is the playing state of an Image's animation.
type imageAnim struct {
	c      *anim.Compositor
	loops  int           // LoopCount: plays before stopping, 0 forever
	plays  int           // plays completed
	dur    time.Duration // how long the shown frame stays
	due    time.Time     // when the shown frame ends
	root   *Root         // the Root the pending timer belongs to
	cancel func()        // the pending timer, nil when none
	// painted is set by Paint and cleared by each new frame: a frame
	// nobody painted means the Image is hidden, scrolled out of view or
	// its window shows no frames, and the animation waits for the next
	// Paint instead of advancing.
	painted bool
	done    bool // all plays shown; the last frame stays
}

// SetAnimation shows an animation, such as one from DecodeAnimation,
// and plays it: each frame stays for its stored duration as browsers
// apply it (anim.EffectiveDuration), on the Root's clock, for the
// animation's LoopCount plays (0 forever), then the last frame stays.
// nil shows nothing, like SetImage(nil).
//
// Frames advance only while the Image is painted: when it, or a widget
// around it, is hidden or removed from the tree, when it is scrolled
// out of view, or when its window shows no frames (minimized, or
// occluded where the desktop stops frames), the animation stops on its
// current frame without keeping the loop awake, and goes on from there
// the next time the Image is painted. SetPaused stops it on purpose.
// It also stays on its current frame while motion is reduced
// (Root.ReducedMotion: the desktop's or the app's setting), and goes
// on when it no longer is.
//
// The Image reads a's frames while it plays; a must not change
// afterwards. SetImage or another SetAnimation ends it. A single-frame
// animation is shown as a still picture.
//
// Status: experimental (2.1). Tested with an offscreen Root only, not
// yet on a real desktop.
func (im *Image) SetAnimation(a *anim.Animation) {
	im.stopAnim()
	if a == nil || len(a.Frames) == 0 || a.Width <= 0 || a.Height <= 0 {
		im.SetImage(nil)
		return
	}
	c := anim.NewCompositor(a)
	canvas, d, ok := c.Next()
	if !ok {
		im.SetImage(nil)
		return
	}
	src := gfx.NewSurface(a.Width, a.Height)
	animCopyFrame(src, canvas)
	im.SetImage(src)
	if len(a.Frames) > 1 {
		im.play = &imageAnim{c: c, loops: a.LoopCount, dur: anim.EffectiveDuration(d)}
	}
}

// Animated reports whether the Image shows an animation of more than
// one frame (playing, paused, waiting to be painted or finished).
func (im *Image) Animated() bool { return im.play != nil }

// SetPaused pauses or resumes the animation on its current frame. It
// makes no difference to a still picture. An app with a reduced-motion
// setting of its own pauses its animated images with it.
func (im *Image) SetPaused(p bool) {
	if im.paused == p {
		return
	}
	im.paused = p
	if p {
		if a := im.play; a != nil && a.cancel != nil {
			a.cancel()
			a.cancel = nil
		}
		return
	}
	im.Invalidate() // the next Paint resumes it
}

// Paused reports whether SetPaused paused the animation.
func (im *Image) Paused() bool { return im.paused }

// stopAnim ends the animation, if any.
func (im *Image) stopAnim() {
	if a := im.play; a != nil && a.cancel != nil {
		a.cancel()
	}
	im.play = nil
}

// detachHook drops the pending frame timer when the Image leaves the
// tree, so a detached animation does not keep its old Root's loop
// awake. The timer's cancel func is kept on the Image's play state, as
// Base.root is already nil here. Back in a tree, the next Paint starts
// it again from the shown frame (paintedAnim), so no attach hook is
// needed: playing on attach, before the Image is painted, would advance
// frames nobody sees.
func (im *Image) detachHook() {
	a := im.play
	if a == nil {
		return
	}
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.root = nil
	a.painted = false
}

// paintedAnim notes that the Image was painted and starts the frame
// timer if the animation was waiting for that.
func (im *Image) paintedAnim() {
	a := im.play
	r := im.Root()
	if a == nil || r == nil || im.paused || a.done {
		return
	}
	if r.ReducedMotion() {
		// The frame stays; the Root repaints everything when motion
		// is no longer reduced, which starts it again.
		if a.cancel != nil {
			a.cancel()
			a.cancel = nil
		}
		return
	}
	a.painted = true
	if a.cancel != nil && a.root == r {
		return
	}
	if a.cancel != nil {
		a.cancel() // a timer on another Root (the Image moved windows)
	}
	// The shown frame has been waiting: it stays its whole duration
	// from now.
	a.due = r.now().Add(a.dur)
	im.schedule(r, a)
}

func (im *Image) schedule(r *Root, a *imageAnim) {
	a.root = r
	a.cancel = r.After(a.due.Sub(r.now()), func() { im.tick(r, a) })
}

// tick shows the next frame if the Image was painted since the last.
func (im *Image) tick(r *Root, a *imageAnim) {
	a.cancel = nil
	if im.play != a || im.Root() != r || im.paused || !a.painted || r.ReducedMotion() {
		return // ended, moved, paused, or not on screen: Paint resumes
	}
	canvas, d, ok := a.c.Next()
	if !ok {
		a.plays++
		if a.loops > 0 && a.plays >= a.loops {
			a.done = true
			return
		}
		a.c.Reset()
		if canvas, d, ok = a.c.Next(); !ok {
			a.done = true
			return
		}
	}
	animCopyFrame(im.src, canvas)
	a.painted = false
	im.Invalidate()
	a.dur = anim.EffectiveDuration(d)
	now := r.now()
	// Keep to the file's timeline, but after a stall start afresh
	// rather than racing through the frames missed.
	if a.due = a.due.Add(a.dur); a.due.Before(now) {
		a.due = now.Add(a.dur)
	}
	im.schedule(r, a)
}

// animCopyFrame copies a composited canvas into dst, premultiplying
// (as gfx.FromImage does, with color.NRGBA's rounding).
func animCopyFrame(dst *gfx.Surface, src *image.NRGBA) {
	w := min(dst.W, src.Rect.Dx())
	h := min(dst.H, src.Rect.Dy())
	for y := 0; y < h; y++ {
		s := src.Pix[y*src.Stride:][: w*4 : w*4]
		d := dst.Pix[y*dst.Stride:][: w*4 : w*4]
		for i := 0; i < len(s); i += 4 {
			a := uint32(s[i+3])
			if a == 0xff {
				d[i], d[i+1], d[i+2], d[i+3] = s[i+2], s[i+1], s[i], 0xff
				continue
			}
			a16 := a | a<<8
			mul := func(c uint8) uint8 {
				v := uint32(c)
				v |= v << 8
				return uint8(v * a16 / 0xffff >> 8)
			}
			d[i], d[i+1], d[i+2], d[i+3] = mul(s[i+2]), mul(s[i+1]), mul(s[i]), uint8(a)
		}
	}
}
