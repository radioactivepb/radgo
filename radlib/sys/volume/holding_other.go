//go:build !darwin

package volume

import "runtime"

// holding returns the volume real is on: where a file is shows in its
// path.
func holding(vols []Volume, real string) (Volume, bool) {
	return containing(vols, real, runtime.GOOS == "windows")
}
