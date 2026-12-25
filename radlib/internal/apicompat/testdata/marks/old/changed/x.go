package changed

// F is marked.
//
// Experimental: new in 0.6.
func F() {}

// Unmarked is not.
func Unmarked() {}

// T is promised.
type T struct {
	// Experimental: new in 0.6.
	A    int
	B    int // Experimental: new in 0.6.
	C, D int // Experimental: new in 0.6.

	E int
}

// M is marked.
//
// Experimental: new in 0.6.
func (T) M() {}

// V is marked.
//
// Experimental: new in 0.6.
var V int

// A group.
//
// Experimental: new in 0.6.
const (
	G1 = 1
	G2 = 2
)

const (
	// Experimental: new in 0.6.
	First = 1

	Second = 2
)

// A mark at the head of a run covers the lines below it, up to a blank
// line or a line with a doc comment of its own.
const (
	P = 1
	// Experimental: new in 0.6.
	Q = 2
	R = 3 // the second of the run
	S = 4

	U = 5
)

type Run struct {
	// Experimental: new in 0.6.
	X int
	Y int
	// Z is promised.
	Z int
}

// A trailing comment marks its own line only.
type Trail struct {
	A int // Experimental: new in 0.6.
	B int
}

// Marked is a marked type: its fields, methods and constants go with it.
//
// Experimental: new in 0.6.
type Marked int

const Value Marked = 1

// Box is marked.
//
// Experimental: new in 0.6.
type Box struct{ W, H int }

// Sentence draws on the pixel grid. Experimental:
// new in 0.4.
func Sentence() {}

// Bare is a mark without a colon. Experimental.
func Bare() {}

// Prose is older. (Experimental: the flag only.)
func Prose() {}

// Named says that F and G are Experimental, new in 0.4.
func Named() {}
