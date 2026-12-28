//go:build !darwin && !(linux && (amd64 || arm64))

package decode

import "git.radon.win/radon/radgo/radlib/media"

// openSystem opens the system's decoder.
func openSystem(t media.Track, o Options) (backend, error) { return nil, ErrUnsupported }
