package ass

import "container/list"

// cache keeps what was used last, up to a size.
type cache[K comparable, V any] struct {
	m         map[K]*list.Element
	l         list.List // of *cached, the latest first
	size, max int
}

type cached[K comparable, V any] struct {
	k    K
	v    V
	size int
}

func newCache[K comparable, V any](max int) cache[K, V] {
	return cache[K, V]{m: map[K]*list.Element{}, max: max}
}

func (c *cache[K, V]) get(k K) (v V, ok bool) {
	e, ok := c.m[k]
	if !ok {
		return v, false
	}
	c.l.MoveToFront(e)
	return e.Value.(*cached[K, V]).v, true
}

// put adds v, which isn't in the cache yet.
func (c *cache[K, V]) put(k K, v V, size int) {
	const entry = 200 // the map and list
	size += entry
	c.m[k] = c.l.PushFront(&cached[K, V]{k, v, size})
	c.size += size
	for c.size > c.max && c.l.Len() > 1 {
		e := c.l.Back()
		o := e.Value.(*cached[K, V])
		c.l.Remove(e)
		delete(c.m, o.k)
		c.size -= o.size
	}
}
