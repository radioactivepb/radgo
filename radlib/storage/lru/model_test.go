package lru

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// model is a deliberately naive cache over int keys and values: slices
// and linear scans, transcribed from the algorithms in DESIGN.md section
// 3, for lockstep comparison with Unlocked.
type model struct {
	policy  Policy
	cap     int
	maxCost int64
	costFn  func(k, v int) int64

	val   map[int]int
	cost  map[int]int64
	freq  map[int]int
	dl    map[int]int64 // deadline in ns of the fake clock; absent: none
	seq   map[int]int
	nseq  int
	lists [numLists][]int // front (index 0) is the oldest
	p     float64
	ev    []string
}

func newModel(policy Policy, capacity int, maxCost int64, costFn func(k, v int) int64) *model {
	return &model{policy: policy, cap: capacity, maxCost: maxCost, costFn: costFn,
		val: map[int]int{}, cost: map[int]int64{}, freq: map[int]int{}, dl: map[int]int64{}, seq: map[int]int{}}
}

func (m *model) emit(k, v int, r Reason) { m.ev = append(m.ev, fmt.Sprintf("%d=%d %v", k, v, r)) }

func (m *model) where(k int) int {
	for l := range m.lists {
		if slices.Contains(m.lists[l], k) {
			return l
		}
	}
	return -1
}

func isResident(l int) bool { return l >= 0 && l != listB1 && l != listB2 && l != listG }

func (m *model) del(k int) {
	l := m.where(k)
	i := slices.Index(m.lists[l], k)
	m.lists[l] = slices.Delete(m.lists[l], i, i+1)
}

func (m *model) push(k, l int) { m.lists[l] = append(m.lists[l], k) }

func (m *model) forget(k int) {
	delete(m.val, k)
	delete(m.cost, k)
	delete(m.freq, k)
	delete(m.dl, k)
	delete(m.seq, k)
}

// evict removes resident k with ReasonEvicted, leaving a ghost on gl
// (or none if gl is -1).
func (m *model) evict(k, gl int) {
	m.emit(k, m.val[k], ReasonEvicted)
	m.del(k)
	m.forget(k)
	if gl >= 0 {
		m.push(k, gl)
	}
}

func (m *model) residents() int {
	n := 0
	for l := range m.lists {
		if isResident(l) {
			n += len(m.lists[l])
		}
	}
	return n
}

func (m *model) total() int64 {
	var n int64
	for _, c := range m.cost {
		n += c
	}
	return n
}

func (m *model) expire(now int64) {
	for {
		best := -1
		for k, d := range m.dl {
			if d <= now && (best < 0 || d < m.dl[best] || d == m.dl[best] && m.seq[k] < m.seq[best]) {
				best = k
			}
		}
		if best < 0 {
			return
		}
		m.emit(best, m.val[best], ReasonExpired)
		m.del(best)
		m.forget(best)
	}
}

func (m *model) use(k int) {
	switch m.policy {
	case PolicyLRU:
		m.del(k)
		m.push(k, listLRU)
	case PolicyARC:
		m.del(k)
		m.push(k, listT2)
	case PolicyS3FIFO:
		m.freq[k] = min(m.freq[k]+1, 3)
	}
}

func (m *model) get(k int, use bool, now int64) (int, bool) {
	m.expire(now)
	if !isResident(m.where(k)) {
		return 0, false
	}
	if use {
		m.use(k)
	}
	return m.val[k], true
}

func (m *model) setDL(k int, ttl, now int64) {
	delete(m.dl, k)
	if ttl > 0 {
		m.dl[k] = now + ttl
		m.nseq++
		m.seq[k] = m.nseq
	}
}

func (m *model) fitCost() int {
	n := 0
	for m.maxCost > 0 && m.total() > m.maxCost && len(m.lists[listLRU]) > 0 {
		m.evict(m.lists[listLRU][0], -1)
		n++
	}
	return n
}

func (m *model) add(k, v int, ttl, now int64) bool {
	m.expire(now)
	cost := int64(1)
	if m.maxCost > 0 && m.costFn != nil {
		cost = m.costFn(k, v)
	}
	reject := m.cap == 0 || cost < 0 || m.maxCost > 0 && cost > m.maxCost
	w := m.where(k)
	if isResident(w) {
		old := m.val[k]
		m.emit(k, old, ReasonReplaced)
		if reject {
			m.del(k)
			m.forget(k)
			m.emit(k, v, ReasonRejected)
			return false
		}
		m.val[k], m.cost[k] = v, cost
		m.setDL(k, ttl, now)
		m.use(k)
		m.fitCost()
		return true
	}
	if reject {
		m.emit(k, v, ReasonRejected)
		return false
	}
	switch m.policy {
	case PolicyLRU:
		m.push(k, listLRU)
	case PolicyARC:
		m.arcInsert(k, w)
	case PolicyS3FIFO:
		m.s3Insert(k, w)
	}
	m.val[k], m.cost[k], m.freq[k] = v, cost, 0
	m.setDL(k, ttl, now)
	if m.policy == PolicyLRU {
		for len(m.lists[listLRU]) > m.cap {
			m.evict(m.lists[listLRU][0], -1)
		}
		m.fitCost()
	}
	return true
}

// arcInsert is cases II-IV of the paper's ARC(c) for a new key in list w.
func (m *model) arcInsert(k, w int) {
	T1, T2, B1, B2 := &m.lists[listT1], &m.lists[listT2], &m.lists[listB1], &m.lists[listB2]
	c := m.cap
	full := len(*T1)+len(*T2) >= c
	switch w {
	case listB1:
		d := 1.0
		if len(*B1) < len(*B2) {
			d = float64(len(*B2)) / float64(len(*B1))
		}
		m.p = min(m.p+d, float64(c))
		if full {
			m.replace(false)
		}
		m.del(k)
		m.push(k, listT2)
		return
	case listB2:
		d := 1.0
		if len(*B2) < len(*B1) {
			d = float64(len(*B1)) / float64(len(*B2))
		}
		m.p = max(m.p-d, 0)
		if full {
			m.replace(true)
		}
		m.del(k)
		m.push(k, listT2)
		return
	}
	L1 := len(*T1) + len(*B1)
	if L1 >= c {
		if len(*T1) < c {
			*B1 = (*B1)[1:]
			if len(*T1)+len(*T2) >= c {
				m.replace(false)
			}
		} else {
			m.evict((*T1)[0], -1)
		}
	} else if L1+len(*T2)+len(*B2) >= c {
		if L1+len(*T2)+len(*B2) >= 2*c && len(*B2) > 0 {
			*B2 = (*B2)[1:]
		}
		if len(*T1)+len(*T2) >= c {
			m.replace(false)
		}
	}
	m.push(k, listT1)
}

func (m *model) replace(inB2 bool) {
	T1, T2 := m.lists[listT1], m.lists[listT2]
	if len(T1) >= 1 && (float64(len(T1)) > m.p || inB2 && float64(len(T1)) == m.p) || len(T2) == 0 {
		m.evict(T1[0], listB1)
	} else {
		m.evict(T2[0], listB2)
	}
}

func (m *model) small() int {
	n := m.cap / 10
	if n == 0 && m.cap >= 2 {
		n = 1
	}
	return n
}

// s3Insert is Algorithm 1's insert for a new key (w: listG for a ghost).
func (m *model) s3Insert(k, w int) {
	if w == listG {
		m.del(k)
	}
	for len(m.lists[listS])+len(m.lists[listM]) >= m.cap {
		m.s3Evict()
	}
	if w == listG || m.small() == 0 {
		m.push(k, listM)
	} else {
		m.push(k, listS)
	}
}

func (m *model) s3Evict() {
	if len(m.lists[listS]) > 0 && (len(m.lists[listS]) >= m.small() || len(m.lists[listM]) == 0) {
		m.s3EvictS()
	} else {
		m.s3EvictM()
	}
}

func (m *model) s3EvictS() {
	for len(m.lists[listS]) > 0 {
		t := m.lists[listS][0]
		if m.freq[t] > 1 {
			m.freq[t] = 0
			m.del(t)
			m.push(t, listM)
			if len(m.lists[listM]) > m.cap-m.small() {
				m.s3EvictM()
			}
			continue
		}
		m.evict(t, listG)
		for len(m.lists[listG]) > m.cap-m.small() {
			m.lists[listG] = m.lists[listG][1:]
		}
		return
	}
}

func (m *model) s3EvictM() {
	for len(m.lists[listM]) > 0 {
		t := m.lists[listM][0]
		if m.freq[t] > 0 {
			m.freq[t]--
			m.del(t)
			m.push(t, listM)
			continue
		}
		m.evict(t, -1)
		return
	}
}

func (m *model) remove(k int, now int64) bool {
	m.expire(now)
	w := m.where(k)
	if w < 0 {
		return false
	}
	if isResident(w) {
		m.emit(k, m.val[k], ReasonRemoved)
	}
	m.del(k)
	m.forget(k)
	return isResident(w)
}

func (m *model) keys(now int64) []int {
	m.expire(now)
	var keys []int
	for _, l := range order {
		keys = append(keys, m.lists[l]...)
	}
	return keys
}

func (m *model) purge(now int64) {
	for _, k := range m.keys(now) {
		m.emit(k, m.val[k], ReasonRemoved)
	}
	ev := m.ev
	*m = *newModel(m.policy, m.cap, m.maxCost, m.costFn)
	m.ev = ev
}

func (m *model) resize(c int, now int64) int {
	m.expire(now)
	m.cap = c
	before := m.residents()
	switch m.policy {
	case PolicyLRU:
		for len(m.lists[listLRU]) > c {
			m.evict(m.lists[listLRU][0], -1)
		}
	case PolicyARC:
		for len(m.lists[listT1])+len(m.lists[listT2]) > c {
			m.replace(false)
		}
		m.p = min(m.p, float64(c))
		for len(m.lists[listT1])+len(m.lists[listB1]) > c && len(m.lists[listB1]) > 0 {
			m.lists[listB1] = m.lists[listB1][1:]
		}
		for len(m.lists[listT1])+len(m.lists[listT2])+len(m.lists[listB1])+len(m.lists[listB2]) > 2*c {
			if len(m.lists[listB2]) > 0 {
				m.lists[listB2] = m.lists[listB2][1:]
			} else {
				m.lists[listB1] = m.lists[listB1][1:]
			}
		}
	case PolicyS3FIFO:
		for len(m.lists[listS])+len(m.lists[listM]) > c {
			m.s3Evict()
		}
		for len(m.lists[listG]) > c-m.small() {
			m.lists[listG] = m.lists[listG][1:]
		}
	}
	return before - m.residents()
}

// checkInvariants checks the structural invariants of the real cache.
func checkInvariants(t *testing.T, c *Unlocked[int, int]) {
	t.Helper()
	l := &c.lists
	n := c.residents()
	if n > c.cap {
		t.Fatalf("%d entries, capacity %d", n, c.cap)
	}
	if c.maxCost > 0 && c.cost > c.maxCost {
		t.Fatalf("cost %d over %d", c.cost, c.maxCost)
	}
	count := 0
	for i := range l {
		count += l[i].n
	}
	if count != len(c.nodes) {
		t.Fatalf("%d list entries, %d map entries", count, len(c.nodes))
	}
	switch c.opt.Policy {
	case PolicyARC:
		if c.p < 0 || c.p > float64(c.cap) || l[listT1].n+l[listB1].n > c.cap || count > 2*c.cap {
			t.Fatalf("ARC invariants: p %g c %d T1 %d T2 %d B1 %d B2 %d", c.p, c.cap, l[listT1].n, l[listT2].n, l[listB1].n, l[listB2].n)
		}
	case PolicyS3FIFO:
		if l[listG].n > c.cap-c.s3Small() {
			t.Fatalf("S3-FIFO ghost queue %d over %d", l[listG].n, c.cap-c.s3Small())
		}
	}
}

// runOps runs ops decoded from data against Unlocked and the model in
// lockstep, comparing every result and the OnEvict sequence.
func runOps(t *testing.T, data []byte) {
	if len(data) < 4 {
		return
	}
	policy := Policy(data[0] % 3)
	capacity := int(data[1] % 17)
	var maxCost int64
	if policy == PolicyLRU && data[2]&1 != 0 {
		maxCost = int64(data[2] >> 1 % 40)
	}
	var ttl time.Duration
	if data[3]&3 == 1 {
		ttl = time.Duration(data[3]>>2) + 1
	}
	data = data[4:]
	costFn := func(k, v int) int64 { return int64((k*7+v)%9) - 1 } // some negative, some over
	var clock int64
	base := time.Unix(1e9, 0)
	var got []string
	c := NewUnlocked[int, int](capacity, &Options[int, int]{
		Policy: policy, MaxCost: maxCost, TTL: ttl,
		Cost:    costFn,
		Now:     func() time.Time { return base.Add(time.Duration(clock)) },
		OnEvict: func(k, v int, r Reason) { got = append(got, fmt.Sprintf("%d=%d %v", k, v, r)) },
	})
	m := newModel(policy, capacity, maxCost, costFn)
	for i := 0; i+1 < len(data); i += 2 {
		op, k := data[i]%12, int(data[i+1]%32)
		v := i
		desc := fmt.Sprintf("op %d key %d (step %d, %v cap %d maxCost %d ttl %v)", op, k, i/2, policy, capacity, maxCost, ttl)
		switch op {
		case 0, 1:
			a, b := c.Add(k, v), m.add(k, v, int64(ttl), clock)
			if a != b {
				t.Fatalf("%s: Add = %v, model %v", desc, a, b)
			}
		case 2:
			tt := time.Duration(data[i+1] >> 5)
			a, b := c.AddTTL(k, v, tt), m.add(k, v, int64(tt), clock)
			if a != b {
				t.Fatalf("%s: AddTTL = %v, model %v", desc, a, b)
			}
		case 3, 4:
			a, aok := c.Get(k)
			b, bok := m.get(k, true, clock)
			if a != b || aok != bok {
				t.Fatalf("%s: Get = %d %v, model %d %v", desc, a, aok, b, bok)
			}
		case 5:
			a, aok := c.Peek(k)
			b, bok := m.get(k, false, clock)
			if a != b || aok != bok || c.Contains(k) != aok {
				t.Fatalf("%s: Peek = %d %v, model %d %v", desc, a, aok, b, bok)
			}
		case 6:
			if a, b := c.Remove(k), m.remove(k, clock); a != b {
				t.Fatalf("%s: Remove = %v, model %v", desc, a, b)
			}
		case 7:
			if k == 0 {
				c.Purge()
				m.purge(clock)
			}
		case 8:
			nc := k % 17
			if a, b := c.Resize(nc), m.resize(nc, clock); a != b {
				t.Fatalf("%s: Resize(%d) = %d, model %d", desc, nc, a, b)
			}
		case 9:
			if policy == PolicyLRU {
				mc := int64(k % 20)
				m.expire(clock)
				m.maxCost = mc
				if a, b := c.ResizeCost(mc), m.fitCost(); a != b {
					t.Fatalf("%s: ResizeCost(%d) = %d, model %d", desc, mc, a, b)
				}
			}
		case 10:
			clock += int64(k % 8)
		case 11:
			if a, b := c.Keys(), m.keys(clock); !slices.Equal(a, b) && !(len(a) == 0 && len(b) == 0) {
				t.Fatalf("%s: Keys = %v, model %v", desc, a, b)
			}
		}
		if !slices.Equal(got, m.ev) {
			t.Fatalf("%s: OnEvict %q, model %q", desc, got, m.ev)
		}
		m.expire(clock)
		if a, b := c.Len(), m.residents(); a != b {
			t.Fatalf("%s: Len = %d, model %d", desc, a, b)
		}
		if a, b := c.Cost(), m.total(); a != b {
			t.Fatalf("%s: Cost = %d, model %d", desc, a, b)
		}
		if !slices.Equal(got, m.ev) {
			t.Fatalf("%s: OnEvict after Len %q, model %q", desc, got, m.ev)
		}
		if c.p != m.p {
			t.Fatalf("%s: ARC p = %g, model %g", desc, c.p, m.p)
		}
		checkInvariants(t, c)
	}
}

func TestModel(t *testing.T) {
	n := 3000
	if testing.Short() {
		n = 600
	}
	r := rand.New(rand.NewPCG(343, 1))
	for i := 0; i < n; i++ {
		data := make([]byte, 4+2*(50+r.IntN(300)))
		for j := range data {
			data[j] = byte(r.Uint32())
		}
		runOps(t, data)
	}
}

func FuzzOps(f *testing.F) {
	f.Add([]byte{0, 4, 0, 0, 0, 1, 0, 2, 3, 1, 0, 3, 0, 4})
	f.Add([]byte{1, 3, 0, 0, 0, 1, 0, 2, 0, 3, 3, 1, 0, 4, 0, 1, 0, 5})
	f.Add([]byte{2, 10, 0, 1, 0, 1, 3, 1, 3, 1, 0, 2, 0, 3, 10, 7, 11, 0})
	f.Add([]byte{0, 8, 31, 5, 0, 1, 0, 2, 10, 3, 9, 5, 11, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		runOps(t, data)
	})
}
