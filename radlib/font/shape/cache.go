package shape

import "sync/atomic"

// dmCache is a small lock-free direct-mapped cache from 31-bit keys to
// 32-bit values, like HarfBuzz's hb_cache_t for cmap and GDEF lookups.
// Fonts are shared between goroutines, so each slot is one atomic word:
// valid bit, key, value.
type dmCache struct {
	e [256]atomic.Uint64
}

func (c *dmCache) get(k uint32) (uint32, bool) {
	v := c.e[k&255].Load()
	if v>>63 == 0 || uint32(v>>32)&0x7fffffff != k {
		return 0, false
	}
	return uint32(v), true
}

func (c *dmCache) set(k, v uint32) {
	if k > 0x7fffffff {
		return
	}
	c.e[k&255].Store(1<<63 | uint64(k)<<32 | uint64(v))
}

// glyphCache keeps what a font has to read a whole glyph for: a
// character drawn again, or a second mark on it, would read it again, and
// a hostile glyph takes a millisecond. It holds at most one entry for each
// glyph of the font, made as glyphs are met, so that text in a real font
// keeps a few small pages. Fonts are shared between goroutines.
type glyphCache[T any] struct {
	pages [256]atomic.Pointer[[256]atomic.Pointer[T]]
}

func (c *glyphCache[T]) get(g uint16) *T {
	if p := c.pages[g>>8].Load(); p != nil {
		return p[g&255].Load()
	}
	return nil
}

func (c *glyphCache[T]) set(g uint16, v *T) {
	p := c.pages[g>>8].Load()
	if p == nil {
		c.pages[g>>8].CompareAndSwap(nil, new([256]atomic.Pointer[T]))
		p = c.pages[g>>8].Load()
	}
	p[g&255].Store(v)
}
