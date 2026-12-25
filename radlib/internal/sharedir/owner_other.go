//go:build !unix

package sharedir

import "io/fs"

// OwnerAndLinks reports no owner and link count: there is no numeric owner
// here, and os does not tell the number of links.
func OwnerAndLinks(fs.FileInfo) (uid int, links uint64, ok bool) { return 0, 0, false }
