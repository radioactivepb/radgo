package lru

import (
	"container/heap"
	"math"
	"time"
)

// maxCostLimit is the largest MaxCost; larger values are clamped so that
// sums of costs cannot overflow.
const maxCostLimit = math.MaxInt64 / 2

// init sets up c as NewUnlocked(capacity, opt) would, panicking on
// programmer errors.
func (c *Unlocked[K, V]) init(capacity int, opt *Options[K, V]) {
	if opt != nil {
		c.opt = *opt
	}
	switch {
	case capacity < 0:
		panic("lru: negative capacity")
	case c.opt.MaxCost < 0:
		panic("lru: negative MaxCost")
	case c.opt.TTL < 0:
		panic("lru: negative TTL")
	case c.opt.Policy > PolicyS3FIFO:
		panic("lru: unknown policy " + c.opt.Policy.String())
	case c.opt.MaxCost > 0 && c.opt.Policy != PolicyLRU:
		panic("lru: MaxCost is only supported with PolicyLRU")
	}
	c.cap = capacity
	c.maxCost = min(c.opt.MaxCost, maxCostLimit)
}

// flush makes the OnEvict calls queued by the operation that just ended.
// The queue is taken first, so callbacks may call c again; if one panics,
// the rest of this operation's calls are dropped.
func (c *Unlocked[K, V]) flush() {
	if len(c.pending) == 0 {
		return
	}
	ev := c.takePending()
	runEvents(c.opt.OnEvict, ev)
}

// takePending returns and clears the queued OnEvict calls.
func (c *Unlocked[K, V]) takePending() []event[K, V] {
	ev := c.pending
	c.pending = nil
	return ev
}

func runEvents[K comparable, V any](f func(K, V, Reason), ev []event[K, V]) {
	for _, e := range ev {
		f(e.key, e.value, e.reason)
	}
}

// emit queues an OnEvict call.
func (c *Unlocked[K, V]) emit(key K, value V, r Reason) {
	if c.opt.OnEvict != nil {
		c.pending = append(c.pending, event[K, V]{key, value, r})
	}
}

// now reads the clock.
func (c *Unlocked[K, V]) now() time.Time {
	if c.opt.Now != nil {
		return c.opt.Now()
	}
	return time.Now()
}

// expire removes the entries whose deadline has passed. It reads the
// clock only when some entry has a deadline, and returns the time read
// (zero if none).
func (c *Unlocked[K, V]) expire() time.Time {
	if len(c.expiry) == 0 {
		return time.Time{}
	}
	now := c.now()
	for len(c.expiry) > 0 && !now.Before(c.expiry[0].deadline) {
		e := c.expiry[0]
		c.drop(e)
		c.emit(e.key, e.value, ReasonExpired)
	}
	return now
}

// resident reports whether e is a resident entry, not a ghost.
func resident[K comparable, V any](e *entry[K, V]) bool {
	switch e.where {
	case listB1, listB2, listG:
		return false
	}
	return true
}

// length is the number of resident entries.
func (c *Unlocked[K, V]) length() int {
	c.expire()
	return c.residents()
}

func (c *Unlocked[K, V]) residents() int {
	return c.lists[listLRU].n + c.lists[listT1].n + c.lists[listT2].n + c.lists[listS].n + c.lists[listM].n
}

func (c *Unlocked[K, V]) totalCost() int64 {
	c.expire()
	return c.cost
}

// move puts e at the back of list l.
func (c *Unlocked[K, V]) move(e *entry[K, V], l uint8) {
	c.lists[e.where].remove(e)
	e.where = l
	c.lists[l].pushBack(e)
}

// drop removes e, resident or ghost, from everything, without an event.
func (c *Unlocked[K, V]) drop(e *entry[K, V]) {
	c.lists[e.where].remove(e)
	delete(c.nodes, e.key)
	if resident(e) {
		c.cost -= e.cost
	}
	if e.heapIndex >= 0 {
		heap.Remove(&c.expiry, e.heapIndex)
	}
}

// ghost turns resident e into a ghost key on list l, releasing its value.
func (c *Unlocked[K, V]) ghost(e *entry[K, V], l uint8) {
	c.cost -= e.cost
	if e.heapIndex >= 0 {
		heap.Remove(&c.expiry, e.heapIndex)
	}
	var zero V
	e.value, e.cost, e.freq, e.deadline = zero, 0, 0, time.Time{}
	c.move(e, l)
}

// evictEntry removes resident e (ReasonEvicted), leaving a ghost on list
// l if l is not 0.
func (c *Unlocked[K, V]) evictEntry(e *entry[K, V], l uint8) {
	key, value := e.key, e.value
	if l != 0 {
		c.ghost(e, l)
	} else {
		c.drop(e)
	}
	c.emit(key, value, ReasonEvicted)
}

// get looks key up; with use, a hit counts as a use.
func (c *Unlocked[K, V]) get(key K, use bool) (V, bool) {
	c.expire()
	e := c.nodes[key]
	if e == nil || !resident(e) {
		var zero V
		return zero, false
	}
	if use {
		c.touch(e)
	}
	return e.value, true
}

// touch records a use of resident e.
func (c *Unlocked[K, V]) touch(e *entry[K, V]) {
	switch c.opt.Policy {
	case PolicyLRU:
		c.move(e, listLRU)
	case PolicyARC:
		c.move(e, listT2) // case I
	case PolicyS3FIFO:
		e.freq = min(e.freq+1, 3)
	}
}

// setDeadline gives resident e a deadline ttl after now (none if ttl is
// zero), reading the clock if now is zero.
func (c *Unlocked[K, V]) setDeadline(e *entry[K, V], ttl time.Duration, now time.Time) {
	if e.heapIndex >= 0 {
		heap.Remove(&c.expiry, e.heapIndex)
	}
	e.deadline = time.Time{}
	if ttl <= 0 {
		return
	}
	if now.IsZero() {
		now = c.now()
	}
	e.deadline = now.Add(ttl)
	c.seq++
	e.seq = c.seq
	heap.Push(&c.expiry, e)
}

// add is Add and AddTTL; ttl 0 means no expiry.
func (c *Unlocked[K, V]) add(key K, value V, ttl time.Duration) bool {
	// Now and Cost are the caller's: before anything changes, as they may
	// panic.
	now := c.expire()
	if ttl > 0 && now.IsZero() {
		now = c.now()
	}
	if c.onChange != nil {
		c.onChange(key, false)
	}
	cost := int64(1)
	if c.maxCost > 0 && c.opt.Cost != nil {
		cost = c.opt.Cost(key, value)
	}
	e := c.nodes[key]
	if e != nil && resident(e) {
		old := e.value
		if c.cap == 0 || cost < 0 || c.maxCost > 0 && cost > c.maxCost {
			c.drop(e)
			c.emit(key, old, ReasonReplaced)
			c.emit(key, value, ReasonRejected)
			return false
		}
		c.emit(key, old, ReasonReplaced)
		e.value = value
		c.cost += cost - e.cost
		e.cost = cost
		c.setDeadline(e, ttl, now)
		c.touch(e)
		c.fitCost()
		return true
	}
	if c.cap == 0 || cost < 0 || c.maxCost > 0 && cost > c.maxCost {
		c.emit(key, value, ReasonRejected)
		return false
	}
	if c.nodes == nil {
		c.nodes = make(map[K]*entry[K, V])
	}
	switch c.opt.Policy {
	case PolicyLRU:
		e = &entry[K, V]{key: key, heapIndex: -1, where: listLRU}
		c.nodes[key] = e
		c.lists[listLRU].pushBack(e)
	case PolicyARC:
		e = c.arcInsert(key, e)
	case PolicyS3FIFO:
		e = c.s3Insert(key, e)
	}
	e.value, e.cost = value, cost
	c.cost += cost
	c.setDeadline(e, ttl, now)
	if c.opt.Policy == PolicyLRU {
		for c.lists[listLRU].n > c.cap {
			c.evictEntry(c.lists[listLRU].front, 0)
		}
		c.fitCost()
	}
	return true
}

// fitCost evicts least recently used entries until the cost bound holds.
func (c *Unlocked[K, V]) fitCost() (n int) {
	for c.maxCost > 0 && c.cost > c.maxCost && c.lists[listLRU].front != nil {
		c.evictEntry(c.lists[listLRU].front, 0)
		n++
	}
	return n
}

// removeKey is Remove.
func (c *Unlocked[K, V]) removeKey(key K) bool {
	c.expire()
	if c.onChange != nil {
		c.onChange(key, false)
	}
	e := c.nodes[key]
	if e == nil {
		return false
	}
	ok := resident(e)
	value := e.value
	c.drop(e)
	if ok {
		c.emit(key, value, ReasonRemoved)
	}
	return ok
}

// order lists the resident lists in Keys order.
var order = [...]uint8{listLRU, listT1, listT2, listS, listM}

func (c *Unlocked[K, V]) keys() []K {
	c.expire()
	keys := make([]K, 0, c.residents())
	for _, l := range order {
		for e := c.lists[l].front; e != nil; e = e.next {
			keys = append(keys, e.key)
		}
	}
	return keys
}

func (c *Unlocked[K, V]) purge() {
	c.expire()
	if c.onChange != nil {
		var zero K
		c.onChange(zero, true)
	}
	for _, l := range order {
		for e := c.lists[l].front; e != nil; e = e.next {
			c.emit(e.key, e.value, ReasonRemoved)
		}
	}
	// Field by field: Cache reads opt without the lock.
	c.nodes = nil
	c.lists = [numLists]list[K, V]{}
	c.expiry = nil
	c.cost, c.p = 0, 0
}

func (c *Unlocked[K, V]) resize(capacity int) int {
	if capacity < 0 {
		panic("lru: negative capacity")
	}
	c.expire()
	c.cap = capacity
	n := 0
	switch c.opt.Policy {
	case PolicyLRU:
		for c.lists[listLRU].n > c.cap {
			c.evictEntry(c.lists[listLRU].front, 0)
			n++
		}
	case PolicyARC:
		n = c.arcResize()
	case PolicyS3FIFO:
		n = c.s3Resize()
	}
	return n
}

func (c *Unlocked[K, V]) resizeCost(maxCost int64) int {
	switch {
	case maxCost < 0:
		panic("lru: negative MaxCost")
	case maxCost > 0 && c.opt.Policy != PolicyLRU:
		panic("lru: MaxCost is only supported with PolicyLRU")
	}
	c.expire()
	c.maxCost = min(maxCost, maxCostLimit)
	return c.fitCost()
}
