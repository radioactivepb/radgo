package dirs

import "git.radon.win/radon/radgo/radlib/unicode/norm"

// normName gives a name one Unicode form: macOS file systems take the
// composed and the decomposed form of a letter for the same.
func normName(s string) string { return norm.NFD.String(s) }
