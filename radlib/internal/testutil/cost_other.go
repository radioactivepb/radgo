//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package testutil

import "time"

// processTime returns -1: the processor time cannot be read here.
func processTime() time.Duration { return -1 }
