//go:build !windows

package filesync

import "os"

// renameFolder renames a folder as a user does. It does not replace a file.
func renameFolder(from, to string) error { return os.Rename(from, to) }
