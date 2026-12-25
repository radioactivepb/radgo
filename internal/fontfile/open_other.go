//go:build !unix

package fontfile

import "os"

func openFile(path string) (*os.File, error) { return os.Open(path) }
