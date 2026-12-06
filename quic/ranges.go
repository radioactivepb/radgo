package quic

// rangeSet is a sorted list of disjoint half-open ranges [start, end).
type rangeSet []span

type span struct{ start, end uint64 }

// add inserts [start, end), merging neighbours.
func (s *rangeSet) add(start, end uint64) {
	if start >= end {
		return
	}
	r := *s
	// find first range whose end >= start
	i := 0
	for i < len(r) && r[i].end < start {
		i++
	}
	j := i
	for j < len(r) && r[j].start <= end {
		start = min(start, r[j].start)
		end = max(end, r[j].end)
		j++
	}
	if i == j {
		r = append(r, span{})
		copy(r[i+1:], r[i:])
		r[i] = span{start, end}
	} else {
		r[i] = span{start, end}
		r = append(r[:i+1], r[j:]...)
	}
	*s = r
}

// contains reports whether every value in [start, end) is in the set.
func (s rangeSet) contains(start, end uint64) bool {
	for _, x := range s {
		if x.start <= start && end <= x.end {
			return true
		}
	}
	return false
}

func (s rangeSet) has(v uint64) bool { return s.contains(v, v+1) }

// prefix returns the end of the range starting at base, or base.
func (s rangeSet) prefix(base uint64) uint64 {
	for _, x := range s {
		if x.start <= base && base < x.end {
			return x.end
		}
	}
	return base
}

// removeBelow drops everything below v.
func (s *rangeSet) removeBelow(v uint64) {
	r := *s
	i := 0
	for i < len(r) && r[i].end <= v {
		i++
	}
	r = r[i:]
	if len(r) > 0 && r[0].start < v {
		r[0].start = v
	}
	*s = r
}

// subtract returns the parts of [start, end) not covered by the set.
func (s rangeSet) subtract(start, end uint64) []span {
	var out []span
	for _, x := range s {
		if x.end <= start {
			continue
		}
		if x.start >= end {
			break
		}
		if x.start > start {
			out = append(out, span{start, x.start})
		}
		start = max(start, x.end)
		if start >= end {
			return out
		}
	}
	if start < end {
		out = append(out, span{start, end})
	}
	return out
}
