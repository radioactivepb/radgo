//go:build !unix

package terminal

import "os"

func ptyReadable(*os.File) bool { return false }
