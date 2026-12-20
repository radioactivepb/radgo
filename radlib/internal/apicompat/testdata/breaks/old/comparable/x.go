package comparable

// Box loosens its constraint: no comparability break.
type Box[T comparable] struct{ v T }

type Gen[T any] struct{ v T }

type Cmp struct{ A int }

type Same struct{ A string }
