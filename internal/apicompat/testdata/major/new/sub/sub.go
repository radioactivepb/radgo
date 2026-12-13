package sub

// T is a type referenced across packages.
type T struct{ A int }

// Kept is unchanged.
func Kept() {}
