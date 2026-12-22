package colorglyph

import (
	"container/list"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// Bitmap colour glyphs (sbix, CBDT) are PNGs in the font. Decoding one
// is the expensive part of drawing it, so each Font keeps its decoded
// bitmaps, and their whole-factor reductions, in a small cache bounded
// by bytes (radui #78). Before, every draw decoded the PNG again.

const (
	// maxBitmapSide caps a bitmap glyph's PNG at this many pixels a
	// side; a larger one draws nothing. Real emoji strikes are at most
	// a few hundred pixels (Apple Color Emoji 160, Noto Color Emoji
	// 136), so this leaves room and keeps one decode at 4 MiB.
	maxBitmapSide = 1024
	// maxBitmapCache is the most bytes of decoded bitmaps one Font
	// keeps. The least recently used are dropped first.
	maxBitmapCache = 16 << 20
	// bitmapEntryOverhead is what the cache charges for one entry on
	// top of its pixels: the map slot, list element, bitmapItem and
	// gfx.Surface struct cost about 550 bytes on 64-bit (measured in
	// review of #78), rounded up here. Without it a hostile font's
	// tiny bitmaps or failed decodes, each charged a few bytes, could
	// grow the cache to gigabytes. With it the cache holds at most
	// maxBitmapCache/bitmapEntryOverhead (16384) entries.
	bitmapEntryOverhead = 1024
)

// pngDecodes counts PNG decodes, for tests.
var pngDecodes atomic.Int64

// bitmapKey names a decoded bitmap: the PNG's bytes, which alias the
// font data and so are fixed for the Font's life, and the whole factor
// it was reduced by (1 for none).
type bitmapKey struct {
	data *byte
	n    int
	k    int
}

type bitmapItem struct {
	key bitmapKey
	s   *gfx.Surface // nil for a PNG that did not decode
}

// bitmapCache is a byte-bounded LRU of decoded bitmaps. It is safe for
// concurrent use; the surfaces it returns are only read.
type bitmapCache struct {
	mu    sync.Mutex
	max   int // bytes; 0 means maxBitmapCache
	bytes int
	ll    list.List // of *bitmapItem, most recently used first
	m     map[bitmapKey]*list.Element
}

// itemBytes is what the cache charges for s: its pixels plus the fixed
// per-entry overhead. A failed decode (nil) is remembered too, so it is
// not retried, and costs the overhead alone.
func itemBytes(s *gfx.Surface) int {
	if s == nil {
		return bitmapEntryOverhead
	}
	return len(s.Pix) + bitmapEntryOverhead
}

// get returns the cached bitmap for k and whether there was one.
func (c *bitmapCache) get(k bitmapKey) (*gfx.Surface, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[k]
	if !ok {
		return nil, false
	}
	c.ll.MoveToFront(e)
	return e.Value.(*bitmapItem).s, true
}

// put adds s under k, dropping the least recently used bitmaps to stay
// within the byte bound. A bitmap bigger than the whole bound is not
// kept.
func (c *bitmapCache) put(k bitmapKey, s *gfx.Surface) {
	c.mu.Lock()
	defer c.mu.Unlock()
	limit := c.max
	if limit <= 0 {
		limit = maxBitmapCache
	}
	n := itemBytes(s)
	if n > limit {
		return
	}
	if c.m == nil {
		c.m = map[bitmapKey]*list.Element{}
	}
	if _, ok := c.m[k]; ok {
		return // another goroutine decoded it too
	}
	for c.bytes+n > limit {
		e := c.ll.Back()
		it := e.Value.(*bitmapItem)
		c.ll.Remove(e)
		delete(c.m, it.key)
		c.bytes -= itemBytes(it.s)
	}
	c.m[k] = c.ll.PushFront(&bitmapItem{key: k, s: s})
	c.bytes += n
}

// bitmap returns the PNG b decoded and reduced by the whole factor k
// (1 for none), from f's cache when it is there, and the pixels it had
// to decode and reduce for it, at least the PNG's bytes. It returns nil
// for a PNG that does not decode or is over maxBitmapSide.
func (f *Font) bitmap(b []byte, k int) (s *gfx.Surface, work int64) {
	if len(b) == 0 {
		return nil, 0
	}
	key := bitmapKey{data: &b[0], n: len(b), k: k}
	if s, ok := f.bitmaps.get(key); ok {
		return s, 0
	}
	if k > 1 {
		var src *gfx.Surface
		if src, work = f.bitmap(b, 1); src != nil {
			s = reduce(src, k)
			work += int64(src.W) * int64(src.H)
		}
	} else {
		s, _ = decodePNG(b)
		work = int64(len(b))
		if s != nil {
			work = max(work, int64(s.W)*int64(s.H))
		}
	}
	f.bitmaps.put(key, s)
	return s, work
}
