//go:build race

package markdown

// raceEnabled is set when the race detector is on (see TestPathological).
const raceEnabled = true

// raceTimeScale multiplies the wall-clock limits of the linear-time tests.
// The race detector slows code 2-20x (Go's race detector docs); measured
// here under load it was 4-14x on these inputs. Limits without -race are
// unchanged.
const raceTimeScale = 10
