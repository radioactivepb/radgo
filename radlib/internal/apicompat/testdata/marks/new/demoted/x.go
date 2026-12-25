package demoted

// Experimental: from now.
func Changed(int) {}

// Experimental: from now.
func Alone() {}

// Experimental: from now.
func Allowed() {}

// Experimental: from now.
type T struct{ A int }

func (T) M() {}

func Back() {}

type Kept struct{ A int }

type I interface {
	M()
	// Experimental: new in 0.7.
	N()
}

// Experimental: new in 0.6.
type J interface {
	M()
	N()
}
