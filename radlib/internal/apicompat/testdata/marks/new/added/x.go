package added

type T struct {
	Field int
	// Experimental: new in 0.7.
	Marked int
	Under  int
}

func (T) Method() {}

func Func() {}

// Experimental: new in 0.7.
func MarkedFunc() {}

const Const = 1

// New is a new type: one entry covers it.
type New struct{ A, B int }

func (New) M() {}

type Base struct{}

// Promoted is listed on Base only.
func (Base) Promoted() {}

type hidden struct{}

// Seen is reachable through Outer only.
func (hidden) Seen() {}

type Outer struct {
	Base
	hidden
}

type extra struct{}

// Quiet is reached through a marked embedded field.
func (extra) Quiet() {}

type Holder struct {
	// Experimental: new in 0.7.
	extra
}

// Target is marked.
//
// Experimental: new in 0.7.
type Target struct{}

// Alias has no mark of its own.
type Alias = Target
