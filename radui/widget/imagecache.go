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
	// fetches with http.NewRequestWithContext is a few lines.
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
// are read and decoded at once (a slow Open, such as a download, holds
// one of those slots while it runs).
//
// Its methods may be called from any goroutine. Make one with
// NewImageCache; the zero ImageCache is not usable.
type ImageCache struct {
	open      func(ctx context.Context, src any) (io.ReadCloser, error)
	maxBytes  int64
	maxPixels int64
	cache     *lru.Cache[imageKey, *gfx.Surface]
	decoding  chan struct{} // a slot per picture being read or decoded

	mu      sync.Mutex
	loading map[imageKey]int // the Load calls under way
	gen     map[any]uint64   // sources removed while they were loading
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
	c.decoding = make(chan struct{}, maxImageLoads())
	return c
}

// maxImageLoads is how many pictures an ImageCache reads and decodes at
// once: min(GOMAXPROCS, 4). Each holds up to MaxBytes of encoded data
// and MaxPixels of decoded pixels.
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
// caller waits any more. Errors are not cached: the next Load tries
// again.
//
// src must be usable as a map key (a string, a struct of strings, a
// pointer). The surface returned is shared with the cache and with
// other callers: do not change it.
func (c *ImageCache) Load(ctx context.Context, src any, w, h int) (*gfx.Surface, error) {
	if src == nil || !reflect.ValueOf(src).Comparable() {
		return nil, fmt.Errorf("%w %T", ErrImageSource, src)
	}
	k := imageKey{src: src}
	k.w, k.h = cacheImageSize(w, h)
	c.mu.Lock()
	k.gen = c.gen[src]
	if c.loading == nil {
		c.loading = map[imageKey]int{}
	}
	c.loading[k]++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.loading[k]--; c.loading[k] == 0 {
			delete(c.loading, k)
		}
		removed := c.gen[src] != k.gen
		c.mu.Unlock()
		if removed {
			c.cache.Remove(k) // in case the load had not begun at the Remove
		}
	}()
	return c.cache.GetOrLoad(ctx, k, c.load)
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
	go func() {
		s, err := c.Load(ctx, src, 0, 0)
		if err != nil {
			done(nil)
			return
		}
		done(s)
	}()
}

// Remove drops every size of src from the cache, for a file that
// changed. A load running for it still finishes for those waiting on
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
}

// Purge empties the cache. Loads running finish as after a Remove.
func (c *ImageCache) Purge() {
	c.outdate(nil, true)
	c.cache.Purge()
}

// Len returns how many pictures the cache holds (one per source and
// size).
func (c *ImageCache) Len() int { return c.cache.Len() }

// Bytes returns the decoded size of the pictures the cache holds.
func (c *ImageCache) Bytes() int64 { return c.cache.Cost() }

// load reads, decodes, orients and downsamples one picture.
func (c *ImageCache) load(ctx context.Context, k imageKey) (*gfx.Surface, error) {
	// Take a slot before reading, not only before decoding: the encoded
	// bytes (up to maxBytes) are held from here on, so the slots bound
	// that memory too.
	select {
	case c.decoding <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-c.decoding }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rc, err := c.open(ctx, k.src)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(rc, c.maxBytes+1))
	rc.Close()
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > c.maxBytes {
		return nil, fmt.Errorf("widget: image over %d bytes: %w", c.maxBytes, ErrTooLarge)
	}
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
