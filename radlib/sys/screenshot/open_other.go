//go:build !unix

package screenshot

import "os"

func openNoBlock(path string) (*os.File, error) { return os.Open(path) }
