package lru

import (
	"container/heap"
	"time"
)

// Lists an entry can be on. Each policy uses some of them:
// LRU: listLRU; ARC: listT1, listT2 (resident) and listB1, listB2
// (ghosts); S3-FIFO: listS, listM (resident) and listG (ghosts).
const (
	listLRU = iota
	listT1
	listT2
	listB1
	listB2
	listS
	listM
	listG
	numLists
)

// entry is a resident entry or a ghost key, on exactly one list.
type entry[K comparable, V any] struct {
	key        K
	value      V
	cost       int64
	deadline   time.Time // zero: no expiry
	heapIndex  int       // index in the expiry heap, -1 if not in it
	seq        uint64    // orders equal deadlines: when the deadline was set
	freq       uint8     // S3-FIFO access counter, 0..3
	where      uint8     // the list the entry is on
	prev, next *entry[K, V]
}

// list is a doubly linked list of entries; front is the oldest (least
// recently used, or first in), back the newest.
type list[K comparable, V any] struct {
	front, back *entry[K, V]
	n           int
}

func (l *list[K, V]) pushBack(e *entry[K, V]) {
	e.prev, e.next = l.back, nil
	if l.back != nil {
		l.back.next = e
	} else {
		l.front = e
	}
	l.back = e
	l.n++
}

func (l *list[K, V]) remove(e *entry[K, V]) {
	if e.prev != nil {
		e.prev.next = e.next
	} else {
		l.front = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		l.back = e.prev
	}
	e.prev, e.next = nil, nil
	l.n--
}

// expiryHeap is a min-heap of entries by deadline.
type expiryHeap[K comparable, V any] []*entry[K, V]

func (h expiryHeap[K, V]) Len() int { return len(h) }
func (h expiryHeap[K, V]) Less(i, j int) bool {
	if !h[i].deadline.Equal(h[j].deadline) {
		return h[i].deadline.Before(h[j].deadline)
	}
	return h[i].seq < h[j].seq
}
func (h expiryHeap[K, V]) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex = i
	h[j].heapIndex = j
}
func (h *expiryHeap[K, V]) Push(x any) {
	e := x.(*entry[K, V])
	e.heapIndex = len(*h)
	*h = append(*h, e)
}
func (h *expiryHeap[K, V]) Pop() any {
	old := *h
	e := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	e.heapIndex = -1
	return e
}

var _ heap.Interface = (*expiryHeap[int, int])(nil)
