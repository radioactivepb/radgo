//go:build !darwin

package dirs

// normName returns s: only macOS takes two Unicode forms for one name.
func normName(s string) string { return s }
