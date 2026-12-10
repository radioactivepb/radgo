//go:build race

package vectorize

// raceEnabled is set when the race detector is on; slow tests scale down.
const raceEnabled = true
