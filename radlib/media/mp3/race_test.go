//go:build race

package mp3

// The race detector makes the decoder about ten times slower, and there
// are no goroutines here for it to look at.
func init() { slow = true }
