// Package sfnthook gives package font/sysfont the other family names of
// a font and its width class, which are not exported API of package font/sfnt. Package sfnt
// fills ReadInfo when it is initialised; nothing else may set it.
package sfnthook

import "io"

// ReadInfo is sfnt.ReadInfo that also returns, from the same read of the
// name table, the font's family names that are not Info.Family: name IDs
// 1 and 16 in every language, and its OS/2 usWidthClass: 1 to 9, 5 is
// normal, 0 if there is none. info is an sfnt.Info.
var ReadInfo func(r io.ReaderAt, i int) (info any, otherFamilies []string, width uint8, n int, err error)
