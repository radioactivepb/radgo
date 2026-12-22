//go:build !windows

package live

import "io"

// reveal does nothing: only the classic Windows console has a window
// that can leave the cursor (see reveal_windows.go).
func reveal(io.Writer) {}
