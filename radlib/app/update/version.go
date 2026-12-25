package update

import "git.radon.win/radon/radgo/radlib/internal/vercmp"

// Compare compares two version strings by Semantic Versioning precedence
// and returns -1, 0 or +1. A leading "v" is ignored, missing components
// count as zero ("1.2" equals "1.2.0"), a pre-release sorts before its
// release ("1.0.0-rc.1" < "1.0.0"), and build metadata after "+" is
// ignored. Strings that are not semantic versions are compared
// component by component, numbers numerically, so "2024.10" > "2024.9".
//
// The suffix git describe adds between tags, which app/build puts in the
// version of an untagged build, is the one exception to Semantic
// Versioning: "1.2.0-3-g1a2b3c4", "1.2.0-dirty" and both together come
// after 1.2.0, not before it, ordered by the number of commits.
func Compare(a, b string) int { return vercmp.Compare(a, b) }
