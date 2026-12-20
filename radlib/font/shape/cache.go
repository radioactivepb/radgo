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
