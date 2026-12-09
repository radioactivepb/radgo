//go:build !race

package eventloop

// raceEnabled turns owner checks on in -race builds.
const raceEnabled = false
