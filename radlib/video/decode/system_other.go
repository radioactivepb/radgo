//go:build !windows && !darwin && !(linux && (amd64 || arm64))

package decode

import "git.radon.win/radon/radgo/radlib/media"

// openSystem opens the system's decoder.
func openSystem(media.Track, Options) (backend, error) { return nil, ErrUnsupported }
