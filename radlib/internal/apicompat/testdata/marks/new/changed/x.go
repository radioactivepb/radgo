package changed

// T is promised.
type T struct {
	A    string
	B    string
	C, D string
	E    string
}

func (T) M(int) {}

func F(int) {}

func Unmarked(int) {}

var V string

const (
	G1 = 10
	G2 = 20
)

const (
	First  = 10
	Second = 20
)

const (
	P = 10
	Q = 20
	R = 30
	S = 40

	U = 50
)

type Run struct {
	X string
	Y string
	Z string
}

type Trail struct {
	A string
	B string
}

type Marked int

const Value Marked = 10

type Box struct{ W int }

func Sentence(int) {}

func Bare(int) {}

func Prose(int) {}

func Named(int) {}
