//go:build !unix && !windows

package update

import "io/fs"

func groupOf(fs.FileInfo) (gid int, ok bool) { return 0, false }
