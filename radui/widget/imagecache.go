package widget

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // GIF pictures for ImageCache
	_ "image/jpeg" // JPEG pictures for ImageCache
	"io"
	"math"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/internal/regfile"
	"git.radon.win/radon/radgo/radlib/image/exif"
	"git.radon.win/radon/radgo/radlib/image/meta"
	"git.radon.win/radon/radgo/radlib/storage/lru"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Limits of an ImageCache, used when the ImageCacheOptions field is
// zero.
const (
	// DefaultImageMaxBytes is how many bytes of one encoded picture an
	// ImageCache reads.
	DefaultImageMaxBytes = 64 << 20
	// DefaultImageMaxPixels is how many pixels (width times height) a
	// picture may have before decoding: about 33.5 million, 128 MiB
	// decoded.
	DefaultImageMaxPixels = 1 << 25
	// DefaultImageCacheBytes is how many bytes of decoded pictures an
	// ImageCache keeps (4 bytes a pixel).
	DefaultImageCacheBytes = 128 << 20
	// DefaultImageDiskBytes is how many bytes of encoded pictures an
	// ImageCache keeps in ImageCacheOptions.DiskDir.
	//
	// Experimental: may change before it is stable.
	DefaultImageDiskBytes = 256 << 20
	// DefaultImageRetries is how many times an ImageCache tries again
	// after a temporary failure (ImageCacheOptions.Temporary).
	//
	// Experimental: may change before it is stable.
	DefaultImageRetries = 3
	// DefaultImageRetryWait is how long an ImageCache waits before the
	// first of those tries.
	//
	// Experimental: may change before it is stable.
	DefaultImageRetryWait = 2 * time.Second
)

// ErrImageSource is returned by ImageCache.Load for a source it cannot
// open: nil, a value that cannot be a map key, or, without
// ImageCacheOptions.Open, anything but a file path.
var ErrImageSource = errors.New("widget: unsupported image source")

// imageSizeStep is the grid, in device pixels, that the sizes an
// ImageCache downsamples to are rounded up to, so that a widget resized
// by a few pixels finds its picture in the cache.
const imageSizeStep = 32

// ImageCacheOptions configures NewImageCache. A nil *ImageCacheOptions
// and the zero value mean file paths only and the Default limits.
type ImageCacheOptions struct {
	// Open, if set, opens a source for reading: a URL, an archive
	// entry, a key into the app's store. It is called on a background
	// goroutine and should stop when ctx is done. Nil opens a string
	// source as the path of a regular file (not a named pipe or a
	// device, which could keep it waiting) and refuses others with
	// ErrImageSource. ImageCache has no HTTP client of its own, to keep
	// net/http out of apps that show only local pictures; an Open that
	// fetches with http.NewRequestWithContext is a few lines, and sets
	// what the request says about the app, such as its User-Agent.
	Open func(ctx context.Context, src any) (io.ReadCloser, error)
	// MaxBytes bounds the encoded bytes read from one source; 0 or negative
	// means DefaultImageMaxBytes. A longer source fails with an error
	// wrapping ErrTooLarge.
	MaxBytes int64
	// MaxPixels bounds a picture's width times height, checked before
	// it is decoded; 0 or negative means DefaultImageMaxPixels. A larger
	// picture fails with an error wrapping ErrTooLarge.
	MaxPixels int64
	// MaxCacheBytes bounds the decoded pictures kept, at 4 bytes a
	// pixel; 0 or negative means DefaultImageCacheBytes. The least recently
	// used go first. A picture larger than the whole bound is returned but
	// not kept.
	MaxCacheBytes int64
	// MaxLoads is how many pictures are read and decoded at once; 0 or
	// negative means min(GOMAXPROCS, 4). Each holds up to MaxBytes of
	// encoded data and MaxPixels of decoded pixels.
	//
	// Experimental: may change before it is stable.
	MaxLoads int
	// MaxQueued, if positive, bounds how many AsyncImages' loads wait
	// for one of the MaxLoads slots. The load asked for longest ago is
	// dropped, and its AsyncImage asks again when it is next painted,
	// so a fast scroll through a long list does not leave a long queue
	// behind. 0 or negative means no bound. Load and LoadAsync are never
	// dropped and do not count.
	//
	// Experimental: may change before it is stable.
	MaxQueued int
	// Temporary, if set, says whether a failure of Open, or of reading
	// what it returned, may pass: a network error, an HTTP 429 or 503.
	// Such a load is tried again, Retries times, after waits that start
	// at RetryWait and double each time, up to a minute. The load holds
	// no slot while it waits, and its callers go on waiting. Nil means
	// no failure is tried again. It is called on a background
	// goroutine.
	//
	// Experimental: may change before it is stable.
	Temporary func(err error) bool
	// Retries is how many times a temporary failure is tried again; 0
	// means DefaultImageRetries, negative none.
	//
	// Experimental: may change before it is stable.
	Retries int
	// RetryWait is the wait before the first of those tries; 0 or
	// negative means DefaultImageRetryWait.
	//
	// Experimental: may change before it is stable.
	RetryWait time.Duration
	// FailedRest, if positive, is how long a source that failed (and
	// was not, or no longer, tried again) rests: Load returns the same
	// error without calling Open, and an AsyncImage showing it asks
	// again once the time has passed. Remove and Purge end the rest. 0
	// or negative means failures are not remembered.
	//
	// Experimental: may change before it is stable.
	FailedRest time.Duration
	// DiskDir, if not empty, is a directory where the encoded pictures
	// that Open returned are kept, so that they are not fetched again
	// after a restart. Only pictures that decoded are kept. A kept
	// picture is used without asking Open, however old it is: Remove
	// drops one, and a DiskKey that includes a version tells new from
	// old. Give it a directory of its own, such as one under
	// os.UserCacheDir; one process should use it at a time. It is
	// ignored when Open is nil, as files are on disk already.
	//
	// Experimental: may change before it is stable.
	DiskDir string
	// MaxDiskBytes bounds the files in DiskDir; 0 or negative means
	// DefaultImageDiskBytes. The least recently used go first, and a
	// picture over an eighth of it is not kept.
	//
	// Experimental: may change before it is stable.
	MaxDiskBytes int64
	// DiskKey, if set, names a source in DiskDir; "" means the source
	// is not kept. Use it to leave out the parts of a signed address
	// that change each time, or to keep sources that are not strings.
	// Nil keeps string sources under the string itself and no others.
	// The directory holds only a hash of the name. DiskKey may be
	// called from any goroutine.
	//
	// Experimental: may change before it is stable.
	DiskKey func(src any) string
}

// ImageCache loads pictures, decodes them, turns them upright by their
// EXIF orientation, downsamples them to the size they are shown at and
// keeps a bounded number in memory, for AsyncImage and
// DocView.LoadImageAsync. Several widgets, views and windows may share
// one cache; DefaultImageCache is the one AsyncImage uses unless told
// otherwise.
//
// It decodes PNG, JPEG and GIF, and any other format registered with
// image.RegisterFormat: import radlib's image/webp, image/bmp or
// image/tiff for those. Pictures come from untrusted files, so the
// encoded size and the pixel count are bounded (MaxBytes, MaxPixels)
// before anything is decoded, and at most min(GOMAXPROCS, 4) pictures
// are read and decoded at once (ImageCacheOptions.MaxLoads; a slow
// Open, such as a download, holds one of those slots while it runs).
// Those waiting for a slot go newest first: the picture asked for last
// is loaded next, so the rows in view come before those scrolled past.
//
// Its methods may be called from any goroutine. Make one with
// NewImageCache; the zero ImageCache is not usable.
type ImageCache struct {
	open      func(ctx context.Context, src any) (io.ReadCloser, error)
	maxBytes  int64
	maxPixels int64
	cache     *lru.Cache[imageKey, *gfx.Surface]

	temporary  func(err error) bool
	retries    int
	retryWait  time.Duration
	failedRest time.Duration
	failed     *lru.Cache[any, imageFailure] // nil without FailedRest
	disk       *imageDisk                    // nil without DiskDir
	now        func() time.Time              // a test's clock
	sleep      func(ctx context.Context, d time.Duration) error

	seq atomic.Uint64 // numbers the asks, for newest first

	mu      sync.Mutex
	loading map[imageKey]*imageAsk // the Load calls under way
	gen     map[any]uint64         // sources removed while they were loading
	queue   imageQueue             // the loads waiting for a slot
}

// imageKey is a cache entry: a source at a size (0, 0 for full size).
// gen sets apart the loads started after a Remove from those still
// running, which a new caller must not join.
type imageKey struct {
	src  any
	gen  uint64
	w, h int
}

// NewImageCache returns an empty cache.
func NewImageCache(opt *ImageCacheOptions) *ImageCache {
	var o ImageCacheOptions
	if opt != nil {
		o = *opt
	}
	c := &ImageCache{open: o.Open, maxBytes: o.MaxBytes, maxPixels: o.MaxPixels}
	if c.open == nil {
		c.open = openImageFile
	}
	if c.maxBytes <= 0 {
		c.maxBytes = DefaultImageMaxBytes
	}
	if c.maxPixels <= 0 {
		c.maxPixels = DefaultImageMaxPixels
	}
	if o.MaxCacheBytes <= 0 {
		o.MaxCacheBytes = DefaultImageCacheBytes
	}
	c.cache = lru.New(math.MaxInt32, &lru.Options[imageKey, *gfx.Surface]{
		MaxCost: o.MaxCacheBytes,
		Cost:    func(_ imageKey, s *gfx.Surface) int64 { return surfaceBytes(s) },
	})
	c.queue.free = o.MaxLoads
	if c.queue.free <= 0 {
		c.queue.free = maxImageLoads()
	}
	c.queue.max = o.MaxQueued
	c.now, c.sleep = time.Now, sleepImage
	c.temporary, c.retries, c.retryWait = o.Temporary, o.Retries, o.RetryWait
	if c.retries == 0 {
		c.retries = DefaultImageRetries
	}
	if c.retryWait <= 0 {
		c.retryWait = DefaultImageRetryWait
	}
	if o.FailedRest > 0 {
		c.failedRest = o.FailedRest
		c.failed = lru.New[any, imageFailure](imageFailures, nil)
	}
	if o.DiskDir != "" && o.Open != nil {
		c.disk = newImageDisk(o.DiskDir, o.MaxDiskBytes, o.DiskKey)
	}
	return c
}

// maxImageLoads is how many pictures an ImageCache reads and decodes at
// once unless ImageCacheOptions.MaxLoads says otherwise.
func maxImageLoads() int { return min(max(1, runtime.GOMAXPROCS(0)), 4) }

var (
	defaultImageCache     *ImageCache
	defaultImageCacheOnce sync.Once
)

// DefaultImageCache returns the cache shared by AsyncImages whose Cache
// is nil, made with the default options (file paths only) on first use.
func DefaultImageCache() *ImageCache {
	defaultImageCacheOnce.Do(func() { defaultImageCache = NewImageCache(nil) })
	return defaultImageCache
}

func openImageFile(_ context.Context, src any) (io.ReadCloser, error) {
	p, ok := src.(string)
	if !ok || p == "" {
		return nil, fmt.Errorf("%w %T", ErrImageSource, src)
	}
	return regfile.Open(p)
}

func surfaceBytes(s *gfx.Surface) int64 { return int64(s.W) * int64(s.H) * 4 }

// cacheImageSize rounds a size in device pixels up to the cache's grid; a
// size with no area means full size (0, 0).
func cacheImageSize(w, h int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	up := func(n int) int { return (n + imageSizeStep - 1) / imageSizeStep * imageSizeStep }
	return up(w), up(h)
}

// Load returns the picture of src, upright, downsampled so that it
// covers w×h device pixels (keeping its aspect; it is never enlarged),
// from the cache or else by opening and decoding it. A w or h of 0 or
// less means full size. The size asked for is rounded up to a grid of
// a few pixels, so the picture may be a little larger than w×h.
//
// Calls for the same source and size share one load: each caller stops
// waiting when its own ctx is done, and the load is cancelled when no
// caller waits any more. Errors are not cached, so the next Load tries
// again, unless ImageCacheOptions.FailedRest says to remember them.
//
// src must be usable as a map key (a string, a struct of strings, a
// pointer). The surface returned is shared with the cache and with
// other callers: do not change it.
func (c *ImageCache) Load(ctx context.Context, src any, w, h int) (*gfx.Surface, error) {
	return c.ask(ctx, src, w, h, c.seq.Add(1), false)
}

// ask is Load with the number of the ask, which orders the queue. A
// droppable ask is an AsyncImage's, which can ask again.
func (c *ImageCache) ask(ctx context.Context, src any, w, h int, seq uint64, droppable bool) (*gfx.Surface, error) {
	if src == nil || !reflect.ValueOf(src).Comparable() {
		return nil, fmt.Errorf("%w %T", ErrImageSource, src)
	}
	k := imageKey{src: src}
	k.w, k.h = cacheImageSize(w, h)
	c.mu.Lock()
	k.gen = c.gen[src]
	if c.loading == nil {
		c.loading = map[imageKey]*imageAsk{}
	}
	a := c.loading[k]
	if a == nil {
		a = &imageAsk{}
		c.loading[k] = a
	}
	a.callers++
	a.seq = max(a.seq, seq)
	if !droppable {
		a.keep++
	}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if !droppable {
			a.keep--
		}
		if a.callers--; a.callers == 0 {
			delete(c.loading, k)
		}
		removed := c.gen[src] != k.gen
		c.mu.Unlock()
		if removed {
			c.cache.Remove(k) // in case the load had not begun at the Remove
		}
	}()
	for {
		if s, ok := c.cache.Get(k); ok {
			return s, nil
		}
		if f, ok := c.resting(src); ok {
			return nil, f.err
		}
		s, err := c.cache.GetOrLoad(ctx, k, c.load)
		// A caller that may not be dropped can join a load just as it is
		// dropped: it asks again.
		if !droppable && errors.Is(err, errImageDropped) {
			continue
		}
		return s, err
	}
}

// outdate has the loads running for src, or for every source when all
// is set, finish without being joined or kept, and returns their keys.
func (c *ImageCache) outdate(src any, all bool) []imageKey {
	c.mu.Lock()
	defer c.mu.Unlock()
	var keys []imageKey
	bumped := map[any]bool{}
	for k := range c.loading {
		if !all && k.src != src {
			continue
		}
		keys = append(keys, k)
		if !bumped[k.src] {
			if c.gen == nil {
				c.gen = map[any]uint64{}
			}
			c.gen[k.src]++
			bumped[k.src] = true
		}
	}
	return keys
}

// cached returns the picture Load would give for src at w×h if the
// cache holds it, without loading.
func (c *ImageCache) cached(src any, w, h int) *gfx.Surface {
	if src == nil || !reflect.ValueOf(src).Comparable() {
		return nil
	}
	k := imageKey{src: src}
	k.w, k.h = cacheImageSize(w, h)
	c.mu.Lock()
	k.gen = c.gen[src]
	c.mu.Unlock()
	s, _ := c.cache.Get(k)
	return s
}

// LoadAsync loads src at full size on a new goroutine and calls done
// with the picture, or with nil when it fails or ctx is done first. Its
// signature is DocView.LoadImageAsync's, so a DocView can share a
// cache with the app's AsyncImages:
//
//	view.LoadImageAsync = cache.LoadAsync
func (c *ImageCache) LoadAsync(ctx context.Context, src any, done func(image.Image)) {
	seq := c.seq.Add(1) // here, not on the goroutine: the order of the calls
	go func() {
		s, err := c.ask(ctx, src, 0, 0, seq, false)
		if err != nil {
			done(nil)
			return
		}
		done(s)
	}()
}

// Remove drops every size of src from the cache, and what DiskDir
// keeps of it, for a file that changed. A load running for it still finishes for those waiting on
// it, but its picture is not kept, and a later Load starts anew.
func (c *ImageCache) Remove(src any) {
	if src == nil || !reflect.ValueOf(src).Comparable() {
		return
	}
	for _, k := range c.outdate(src, false) {
		c.cache.Remove(k)
	}
	for _, k := range c.cache.Keys() {
		if k.src == src {
			c.cache.Remove(k)
		}
	}
	if c.failed != nil {
		c.failed.Remove(src)
	}
	if c.disk != nil {
		c.disk.remove(c.disk.keyOf(src))
	}
}

// Purge empties the cache in memory and forgets failures; DiskDir keeps
// its files. Loads running finish as after a Remove.
func (c *ImageCache) Purge() {
	c.outdate(nil, true)
	c.cache.Purge()
	if c.failed != nil {
		c.failed.Purge()
	}
}

// Len returns how many pictures the cache holds (one per source and
// size).
func (c *ImageCache) Len() int { return c.cache.Len() }

// Bytes returns the decoded size of the pictures the cache holds.
func (c *ImageCache) Bytes() int64 { return c.cache.Cost() }

// load gets one picture, trying again after temporary failures, and
// remembers a source that failed.
func (c *ImageCache) load(ctx context.Context, k imageKey) (*gfx.Surface, error) {
	wait := c.retryWait
	for tries := 0; ; tries++ {
		s, temporary, err := c.attempt(ctx, k)
		if err == nil {
			return s, nil
		}
		if !temporary || tries >= c.retries || ctx.Err() != nil {
			if !errors.Is(err, errImageDropped) && ctx.Err() == nil {
				c.rest(k, err)
			}
			return nil, err
		}
		if err := c.sleep(ctx, wait); err != nil {
			return nil, err
		}
		wait = min(2*wait, max(c.retryWait, maxImageRetryWait))
	}
}

// attempt reads a picture from the disk cache or from Open, and decodes
// it. It holds one of the slots while it runs. temporary says that the
// error may pass.
func (c *ImageCache) attempt(ctx context.Context, k imageKey) (s *gfx.Surface, temporary bool, err error) {
	// Take a slot before reading, not only before decoding: the encoded
	// bytes (up to maxBytes) are held from here on, so the slots bound
	// that memory too.
	if err := c.acquire(ctx, k); err != nil {
		return nil, false, err
	}
	defer c.release()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	var name string
	if c.disk != nil {
		name = c.disk.keyOf(k.src)
		if data, ok := c.disk.get(name, c.maxBytes); ok {
			s, err := c.decode(ctx, k, data)
			if err == nil || ctx.Err() != nil {
				return s, false, err
			}
			c.disk.remove(name) // damaged, or no longer within the limits
		}
	}
	rc, err := c.open(ctx, k.src)
	if err != nil {
		return nil, c.temporary != nil && c.temporary(err), err
	}
	data, err := io.ReadAll(io.LimitReader(rc, c.maxBytes+1))
	rc.Close()
	if err != nil {
		return nil, c.temporary != nil && c.temporary(err), err
	}
	if int64(len(data)) > c.maxBytes {
		return nil, false, fmt.Errorf("widget: image over %d bytes: %w", c.maxBytes, ErrTooLarge)
	}
	s, err = c.decode(ctx, k, data)
	if err == nil && name != "" {
		c.disk.put(name, data, func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.gen[k.src] == k.gen && ctx.Err() == nil // not removed since
		})
	}
	return s, false, err
}

// decode decodes, orients and downsamples an encoded picture.
func (c *ImageCache) decode(ctx context.Context, k imageKey, data []byte) (*gfx.Surface, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("widget: image: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("widget: image has no pixels")
	}
	if int64(cfg.Width) > c.maxPixels/int64(cfg.Height) {
		return nil, fmt.Errorf("widget: image of %d×%d pixels: %w", cfg.Width, cfg.Height, ErrTooLarge)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("widget: image: %w", err)
	}
	s := gfx.FromImage(img)
	o := imageOrientation(data)
	if k.w > 0 && k.h > 0 {
		tw, th := k.w, k.h
		if o >= 5 { // turned a quarter: the stored picture is h×w
			tw, th = th, tw
		}
		f := max(float64(tw)/float64(s.W), float64(th)/float64(s.H))
		if f < 1 {
			w := max(1, int(math.Ceil(float64(s.W)*f)))
			h := max(1, int(math.Ceil(float64(s.H)*f)))
			s = gfx.Resize(s, w, h, gfx.ResampleArea)
		}
	}
	if o > 1 {
		s = gfx.FromImage(exif.Orient(s, o))
	}
	return s, nil
}

// imageOrientation returns the EXIF orientation of an encoded picture,
// 1 when it has none.
func imageOrientation(data []byte) int {
	m, err := meta.ReadBytes(data)
	if err != nil || len(m.EXIF) == 0 {
		return 1
	}
	e, err := exif.Parse(m.EXIF)
	if err != nil {
		return 1
	}
	if o := e.Orientation(); o >= 1 && o <= 8 {
		return o
	}
	return 1
}
