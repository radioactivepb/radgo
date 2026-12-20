package comparable

// Box loosens its constraint: no comparability break.
type Box[T any] struct{ v T }

type Gen[T any] struct {
	v T
	f []int
}

type Cmp struct {
	A int
	f func()
}

type Same struct {
	A string
	b [2]int
}
