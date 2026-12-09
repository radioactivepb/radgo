//go:build race

package property

// raceTimeScale multiplies the wall-clock limits of the linear-time tests.
// The race detector slows code 2-20x (Go's race detector docs); measured
// here under load it was 4-14x on these inputs. Limits without -race are
// unchanged.
const raceTimeScale = 10
