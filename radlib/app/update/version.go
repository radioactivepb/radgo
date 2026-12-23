package update

import "git.radon.win/radon/radgo/radlib/internal/vercmp"

// Compare compares two version strings by Semantic Versioning precedence
// and returns -1, 0 or +1. A leading "v" is ignored, missing components
// count as zero ("1.2" equals "1.2.0"), a pre-release sorts before its
// release ("1.0.0-rc.1" < "1.0.0"), and build metadata after "+" is
// ignored. Strings that are not semantic versions are compared
// component by component, numbers numerically, so "2024.10" > "2024.9".
func Compare(a, b string) int { return vercmp.Compare(a, b) }
