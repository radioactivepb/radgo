package widget

import (
	"context"
	"errors"
	"image"
	"math"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
)

// AsyncImage shows a picture loaded in the background from a source (a
// file path, or whatever its cache's Open understands): thumbnails in a
// file manager or gallery, chat avatars, cover art. It shows a
// placeholder until the picture comes, and the picture downsampled to
// the size it is shown at (in device pixels), from an ImageCache shared
// with other AsyncImages.
//
// The load starts when the image is first painted, so an image that is
// never on screen loads nothing, and runs as a Root.Go task (listed by
// Root.Tasks while it runs). It is cancelled when the image leaves the
// Root's tree (a List row scrolled out of view and recycled, a closed
// page), when SetSource changes the source, and when the window closes;
// the cache then stops the work if no other widget waits for the same
// picture. A picture already in the cache is shown at once, without a
// task. A load that failed is not tried again until SetSource or
// Reload, unless the cache's FailedRest says when; see
// ImageCacheOptions for the order loads run in and for retries. When
// the image is resized past the cache's size grid it loads
// the picture again at the new size, showing the old one meanwhile.
//
// An AsyncImage does not size itself from its picture, which is not
// known until it is loaded (and a size that changes as pictures arrive
// would move the layout): it measures as small as its constraints
// allow, so give it a size with MinW and MinH (and MaxW, MaxH), or put
// it where its container stretches it.
//
// Use it on the UI goroutine. The zero AsyncImage is usable and shows
// its placeholder until SetSource.
type AsyncImage struct {
	Base
	// Fit says how the picture and the placeholder fill the widget;
	// FitContain by default.
	Fit Fit
	// Placeholder is shown while the picture loads and when it fails to
	// load. Nil fills the widget with the theme's Field colour.
	Placeholder image.Image
	// Cache is where pictures are loaded and kept; nil means
	// DefaultImageCache(). Set it before the first paint.
	Cache *ImageCache
	// OnLoad, if set, is called on the UI goroutine when a load ends,
	// with nil when the picture is shown and the error otherwise. It
	// is not called for a cancelled load, nor for a picture the cache
	// already held.
	OnLoad func(err error)

	src   any
	pic   *gfx.Surface
	picW  int // the device size pic was asked for, on the cache's grid
	picH  int
	task  *Task
	taskW int // the device size task loads
	taskH int
	err   error
	failW int // the device size that failed: not retried until SetSource or Reload
	failH int
	// retryAt, if set, is when the cache's rest of the failed source
	// ends.
	retryAt time.Time
	ph      *gfx.Surface // Placeholder converted
	phOf    image.Image
}

// NewAsyncImage returns an AsyncImage showing src once loaded.
func NewAsyncImage(src any) *AsyncImage {
	a := &AsyncImage{}
	a.src = src
	return a
}

// Source returns the source shown.
func (a *AsyncImage) Source() any { return a.src }

// SetSource shows src instead, cancelling a load still running. Setting
// the source already shown does nothing (use Reload to load it again);
// nil shows the placeholder.
func (a *AsyncImage) SetSource(src any) {
	if sameSource(src, a.src) {
		return
	}
	a.src = src
	a.reset()
}

// sameSource compares sources without panicking on ones that cannot be
// compared.
func sameSource(x, y any) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return x == y
}

// Reload drops the source's pictures from the cache and loads it again
// at the next paint, for a file that changed.
func (a *AsyncImage) Reload() {
	if a.src != nil {
		a.cache().Remove(a.src)
	}
	a.reset()
}

func (a *AsyncImage) reset() {
	a.cancel()
	a.pic, a.picW, a.picH = nil, 0, 0
	a.err, a.failW, a.failH, a.retryAt = nil, 0, 0, time.Time{}
	a.Invalidate()
}

// cancel stops the running load, if any.
func (a *AsyncImage) cancel() {
	if a.task != nil {
		a.task.Cancel()
		a.task = nil
	}
}

// Loaded reports whether the picture is shown (at some size).
func (a *AsyncImage) Loaded() bool { return a.pic != nil }

// Loading reports whether a load is running.
func (a *AsyncImage) Loading() bool { return a.task != nil }

// Err returns the error of the last load that failed for the source
// shown, or nil.
func (a *AsyncImage) Err() error { return a.err }

func (a *AsyncImage) cache() *ImageCache {
	if a.Cache != nil {
		return a.Cache
	}
	return DefaultImageCache()
}

// Measure returns the smallest size c allows (Widget); see AsyncImage.
func (a *AsyncImage) Measure(c Constraints) Size { return c.Clamp(Size{}) }

// detachHook cancels the load when the image leaves the tree; it loads
// again when painted.
func (a *AsyncImage) detachHook() { a.cancel() }

// deviceSize is the widget's size in device pixels, rounded to the
// cache's grid.
func (a *AsyncImage) deviceSize() (int, int) {
	r := a.Root()
	if r == nil {
		return 0, 0
	}
	s := r.scale()
	b := a.Bounds()
	w, h := b.W*s, b.H*s
	if !(w >= 1 && h >= 1) || w > math.MaxInt32 || h > math.MaxInt32 {
		return 0, 0
	}
	return cacheImageSize(int(math.Ceil(w)), int(math.Ceil(h)))
}

// want starts a load of the picture at the widget's size, or takes it
// from the cache, unless it is shown, loading or failed at that size.
func (a *AsyncImage) want() {
	w, h := a.deviceSize()
	if a.src == nil || w == 0 {
		return
	}
	if a.pic != nil && a.picW == w && a.picH == h ||
		a.task != nil && a.taskW == w && a.taskH == h ||
		a.err != nil && a.failW == w && a.failH == h &&
			(a.retryAt.IsZero() || a.cache().now().Before(a.retryAt)) {
		return
	}
	c := a.cache()
	if s := c.cached(a.src, w, h); s != nil {
		a.cancel()
		a.pic, a.picW, a.picH = s, w, h
		return
	}
	a.cancel()
	src := a.src
	seq := c.seq.Add(1) // here, not on the task's goroutine: the order of the paints
	var got *gfx.Surface
	var t *Task
	t = a.Root().Go(context.Background(), func(ctx context.Context, _ func(TaskProgress)) error {
		s, err := c.ask(ctx, src, w, h, seq, true)
		got = s
		return err
	}, &TaskOptions{Name: stringsOf(a).LoadingImage, OnDone: func(err error) {
		if a.task != t {
			return // cancelled, or replaced by a newer load
		}
		a.task = nil
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return // the window closed
			}
			if errors.Is(err, errImageDropped) {
				// Newer loads pushed it out of the queue. Ask again when
				// painted, which is soon if it is still in view.
				if r := a.Root(); r != nil {
					r.After(imageAskAgain, a.Invalidate)
				}
				a.accessChanged()
				return
			}
			a.err, a.failW, a.failH, a.retryAt = err, w, h, time.Time{}
			if f, ok := c.resting(src); ok {
				a.retryAt = f.until
				if r := a.Root(); r != nil {
					r.After(f.until.Sub(c.now()), a.Invalidate)
				}
			}
		} else {
			a.pic, a.picW, a.picH = got, w, h
			a.err, a.retryAt = nil, time.Time{}
		}
		a.Invalidate()
		a.accessChanged()
		if a.OnLoad != nil {
			a.OnLoad(err)
		}
	}})
	a.task, a.taskW, a.taskH = t, w, h
}

// Paint draws the picture, or the placeholder, and starts the load
// (Widget).
func (a *AsyncImage) Paint(p *Painter) {
	a.want()
	r := a.Bounds()
	var s *gfx.Surface
	if a.pic != nil {
		s = a.pic
	} else {
		if a.Placeholder != a.phOf {
			a.ph, a.phOf = nil, a.Placeholder
			if a.Placeholder != nil {
				if v, ok := a.Placeholder.(*gfx.Surface); ok {
					a.ph = v
				} else {
					a.ph = gfx.FromImage(a.Placeholder)
				}
			}
		}
		s = a.ph
		if s == nil {
			p.Fill(r, p.Theme.Field)
			return
		}
	}
	if s.W == 0 || s.H == 0 {
		return
	}
	// The natural size is the picture's in logical pixels, for FitNone.
	k := 1.0
	if root := a.Root(); root != nil {
		k = root.scale()
	}
	dst := fitIn(a.Fit, Size{W: float64(s.W) / k, H: float64(s.H) / k}, r)
	p.Save()
	p.Clip(r)
	p.Canvas.DrawImage(s, dst)
	p.Restore()
}

// Access describes the image as an image named by Base.Label, busy
// while it loads; without a label it is decoration and screen readers
// skip it.
func (a *AsyncImage) Access(c *AccessContext) {
	if a.Label != "" {
		c.Node.Role = a11y.RoleImage
		if a.task != nil {
			c.Node.States |= a11y.Busy
		}
	}
}
