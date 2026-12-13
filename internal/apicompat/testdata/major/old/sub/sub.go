package sub

// T is a type referenced across packages.
type T struct{ A int }

// Gone is removed in v2.
func Gone() {}

// Kept is unchanged.
func Kept() {}
