//go:build !unix && !windows

package elevate

func isElevated() bool { return false }
