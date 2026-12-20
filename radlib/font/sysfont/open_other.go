//go:build !unix

package sysfont

import "os"

// openFont opens a font file for reading.
func openFont(path string) (*os.File, error) { return os.Open(path) }
