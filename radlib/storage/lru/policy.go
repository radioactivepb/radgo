package lru

// ARC, after N. Megiddo and D. S. Modha, "ARC: A Self-Tuning, Low
// Overhead Replacement Cache", USENIX FAST 2003, figure "ARC(c)": cases
// I-IV and the subroutine REPLACE. Extensions for a cache API, which the
// paper does not define (DESIGN.md section 3): REPLACE runs only when
// T1 and T2 together hold c entries, since Remove and expiry can leave
// room while ghosts remain; Resize evicts by REPLACE, clamps p and trims
// B1, then B2. The deltas are the paper's real-valued ratios, so p is a
// real number: cutting them to integers moves p less than ARC does and
// changes what is evicted.

// arcInsert makes key resident on behalf of Add; g is its ghost entry, if
// any. It returns the entry, already on T1 or T2.
func (c *Unlocked[K, V]) arcInsert(key K, g *entry[K, V]) *entry[K, V] {
	t1, t2, b1, b2 := &c.lists[listT1], &c.lists[listT2], &c.lists[listB1], &c.lists[listB2]
	full := func() bool { return t1.n+t2.n >= c.cap }
	if g != nil {
		inB2 := g.where == listB2
		if !inB2 { // case II
			d := 1.0
			if b1.n < b2.n {
				d = float64(b2.n) / float64(b1.n)
			}
			c.p = min(c.p+d, float64(c.cap))
		} else { // case III
			d := 1.0
			if b2.n < b1.n {
				d = float64(b1.n) / float64(b2.n)
			}
			c.p = max(c.p-d, 0)
		}
		if full() {
			c.arcReplace(inB2)
		}
		c.move(g, listT2)
		return g
	}
	// Case IV.
	switch l1 := t1.n + b1.n; {
	case l1 >= c.cap:
		if t1.n < c.cap {
			c.drop(b1.front)
			if full() {
				c.arcReplace(false)
			}
		} else {
			c.evictEntry(t1.front, 0)
		}
	case l1+t2.n+b2.n >= c.cap:
		if l1+t2.n+b2.n >= 2*c.cap && b2.front != nil {
			c.drop(b2.front)
		}
		if full() {
			c.arcReplace(false)
		}
	}
	e := &entry[K, V]{key: key, heapIndex: -1, where: listT1}
	c.nodes[key] = e
	t1.pushBack(e)
	return e
}

// arcReplace is REPLACE(x, p); inB2 says whether x is in B2.
func (c *Unlocked[K, V]) arcReplace(inB2 bool) {
	t1, t2 := &c.lists[listT1], &c.lists[listT2]
	if t1.n >= 1 && (float64(t1.n) > c.p || inB2 && float64(t1.n) == c.p) || t2.n == 0 {
		c.evictEntry(t1.front, listB1)
	} else {
		c.evictEntry(t2.front, listB2)
	}
}

func (c *Unlocked[K, V]) arcResize() int {
	t1, t2, b1, b2 := &c.lists[listT1], &c.lists[listT2], &c.lists[listB1], &c.lists[listB2]
	n := 0
	for t1.n+t2.n > c.cap {
		c.arcReplace(false)
		n++
	}
	c.p = min(c.p, float64(c.cap))
	for t1.n+b1.n > c.cap && b1.n > 0 {
		c.drop(b1.front)
	}
	for t1.n+t2.n+b1.n+b2.n > 2*c.cap {
		if b2.n > 0 {
			c.drop(b2.front)
		} else {
			c.drop(b1.front)
		}
	}
	return n
}

// S3-FIFO, after J. Yang, Y. Zhang, Z. Qiu, Y. Yue and K. V. Rashmi,
// "FIFO queues are all you need for cache eviction", SOSP 2023,
// Algorithm 1: a small queue S of a tenth of the capacity (at least one
// entry when the capacity is two or more; none for capacity one), a main
// queue M with the rest, a ghost queue G of at most |M|'s capacity keys,
// and a counter per entry capped at 3. "M is full" is read as "M holds
// more than its capacity", as libCacheSim's S3-FIFO checks it, and an
// entry moved from S to M starts there with its counter at 0.

func (c *Unlocked[K, V]) s3Small() int {
	n := c.cap / 10
	if n == 0 && c.cap >= 2 {
		n = 1
	}
	return n
}

// s3Insert makes key resident on behalf of Add; g is its ghost entry, if
// any.
func (c *Unlocked[K, V]) s3Insert(key K, g *entry[K, V]) *entry[K, V] {
	if g != nil {
		c.drop(g) // evicting below may trim G
	}
	for c.lists[listS].n+c.lists[listM].n >= c.cap {
		c.s3Evict()
	}
	e := &entry[K, V]{key: key, heapIndex: -1, where: listS}
	if g != nil || c.s3Small() == 0 {
		e.where = listM
	}
	c.nodes[key] = e
	c.lists[e.where].pushBack(e)
	return e
}

func (c *Unlocked[K, V]) s3Evict() {
	s, m := &c.lists[listS], &c.lists[listM]
	if s.n > 0 && (s.n >= c.s3Small() || m.n == 0) {
		c.s3EvictS()
	} else {
		c.s3EvictM()
	}
}

func (c *Unlocked[K, V]) s3EvictS() {
	s, m, g := &c.lists[listS], &c.lists[listM], &c.lists[listG]
	mainCap := c.cap - c.s3Small()
	for s.n > 0 {
		t := s.front
		if t.freq > 1 {
			t.freq = 0
			c.move(t, listM)
			if m.n > mainCap {
				c.s3EvictM()
			}
			continue
		}
		c.evictEntry(t, listG)
		for g.n > mainCap {
			c.drop(g.front)
		}
		return
	}
}

func (c *Unlocked[K, V]) s3EvictM() {
	m := &c.lists[listM]
	for m.n > 0 {
		t := m.front
		if t.freq > 0 {
			t.freq--
			c.move(t, listM)
			continue
		}
		c.evictEntry(t, 0)
		return
	}
}

func (c *Unlocked[K, V]) s3Resize() int {
	before := c.residents()
	for c.lists[listS].n+c.lists[listM].n > c.cap {
		c.s3Evict()
	}
	for g := &c.lists[listG]; g.n > c.cap-c.s3Small(); {
		c.drop(g.front)
	}
	return before - c.residents()
}
