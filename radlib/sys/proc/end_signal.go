//go:build !windows

package proc

// endSignal is what End signals with: here sendSignal already returns a
// refusal.
func endSignal(p Process, force bool) error { return sendSignal(p, force) }
