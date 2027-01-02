package codec

import "sync"

// RowSteps hands out the rows of a frame for the second of two steps, in which
// a row needs those of the first step up to some rows below it. The first is
// done in parts, for which each row has to be finished before the next.
type RowSteps struct {
	mu    sync.Mutex
	parts []int // that are left, by row
	done  int   // rows that are finished in the first step
	next  int   // the first row that wasn't handed out
}

// Reset prepares for a frame.
func (r *RowSteps) Reset(rows, parts int) {
	if cap(r.parts) < rows {
		r.parts = make([]int, rows)
	}
	r.parts = r.parts[:rows]
	for i := range r.parts {
		r.parts[i] = parts
	}
	r.done, r.next = 0, 0
}

// Finish says that a part of a row is finished in the first step, and returns
// how many rows are, from the first one on.
func (r *RowSteps) Finish(row int) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.parts[row]--
	for r.done < len(r.parts) && r.parts[r.done] == 0 {
		r.done++
	}
	return r.done
}

// Next returns the next row for the second step, if the first is finished for
// it and for the rows up to below further down. Every row is returned once. A
// goroutine that has called Finish calls it until there is none.
func (r *RowSteps) Next(below int) (row int, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.next >= len(r.parts) || r.done < min(r.next+below+1, len(r.parts)) {
		return 0, false
	}
	r.next++
	return r.next - 1, true
}
