package testutil

import "time"

// Cost runs f and returns how long it took: the time on the clock, or the
// processor time of the whole process where that is less. A busy machine
// stretches the first and hardly the second. It is only for bounding work
// the processor does, since waiting costs no processor time.
func Cost(f func()) time.Duration {
	start, cpu := time.Now(), processTime()
	f()
	d := time.Since(start)
	if cpu >= 0 {
		d = min(d, processTime()-cpu)
	}
	return d
}
