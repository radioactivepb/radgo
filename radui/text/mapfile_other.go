//go:build !darwin && !linux

package text

import "os"

// mapFile returns the content of the file at path. Only macOS has files to
// map (see addPingFang).
func mapFile(path string) ([]byte, error) { return os.ReadFile(path) }
