//go:build !unix

package nowplaying

import "os"

// artOpenFlags: see artopen_unix.go.
const artOpenFlags = os.O_RDONLY
