//go:build race

package svg

// raceTimeScale multiplies the wall-clock limits of the bomb tests. The
// race detector slows code 2-20x (Go's race detector docs); measured
// here it was about 4x on TestNestedReferenceBombs (3.4 s for the whole
// test without -race, up to 12 s for one input with it). Limits without
// -race are unchanged.
const raceTimeScale = 10
