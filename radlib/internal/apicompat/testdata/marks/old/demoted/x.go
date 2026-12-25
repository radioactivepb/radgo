package demoted

func Changed() {}

func Alone() {}

func Allowed() {}

type T struct{ A int }

func (T) M() {}

// Back has lost its mark.
//
// Experimental: new in 0.6.
func Back() {}

// Kept is a type that joins the promise.
//
// Experimental: new in 0.6.
type Kept struct{ A int }

type I interface{ M() }

// J is marked.
//
// Experimental: new in 0.6.
type J interface{ M() }
