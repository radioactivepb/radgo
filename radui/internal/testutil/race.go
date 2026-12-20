//go:build race

package testutil

// RaceEnabled reports whether the race detector is on. The heaviest
// single-goroutine UI tests use their -short sizes under -race, where they
// run several times slower and find little.
const RaceEnabled = true
