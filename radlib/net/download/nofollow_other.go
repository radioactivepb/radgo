//go:build !unix

package download

// oNoFollow is 0 where the system has no O_NOFOLLOW; openPart's Lstat
// and os.SameFile checks still refuse a link.
const oNoFollow = 0
