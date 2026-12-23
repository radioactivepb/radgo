// Package sfnthook gives package font/sysfont the other family names of
// a font, which are not exported API of package font/sfnt. Package sfnt
// fills ReadInfo when it is initialised; nothing else may set it.
package sfnthook

import "io"

// ReadInfo is sfnt.ReadInfo that also returns, from the same read of the
// name table, the font's family names that are not Info.Family: name IDs
// 1 and 16 in every language. info is an sfnt.Info.
var ReadInfo func(r io.ReaderAt, i int) (info any, otherFamilies []string, n int, err error)
