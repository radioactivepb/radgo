package codec

import (
	"slices"
	"sync"
	"testing"
)

// Each row comes once, in order, and not before the one below it is finished.
func TestRowSteps(t *testing.T) {
	var s RowSteps
	for rows := 1; rows < 20; rows++ {
		const parts = 3
		s.Reset(rows, parts)
		var mu sync.Mutex
		var got []int
		finished := make([]int, rows+1)
		var wg sync.WaitGroup
		for range parts {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for r := range rows {
					mu.Lock()
					finished[r]++
					mu.Unlock()
					s.Finish(r)
					for {
						mu.Lock()
						r, ok := s.Next(1)
						if ok {
							if got = append(got, r); finished[r] < parts || r+1 < rows && finished[r+1] < parts {
								t.Errorf("row %d of %d comes too early", r, rows)
							}
						}
						mu.Unlock()
						if !ok {
							break
						}
					}
				}
			}()
		}
		wg.Wait()
		if len(got) != rows || !slices.IsSorted(got) {
			t.Errorf("%d rows: got %v", rows, got)
		}
	}
}
