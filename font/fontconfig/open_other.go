//go:build !unix

package fontconfig

import "os"

// openFile opens a configuration file or directory for reading.
func openFile(path string) (*os.File, error) { return os.Open(path) }
