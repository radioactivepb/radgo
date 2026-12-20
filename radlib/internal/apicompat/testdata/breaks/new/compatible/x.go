package compatible

type T struct {
	A int
	B int
}

func (T) M() {}
func (T) N() {}

type S interface {
	M()
	N()
	s()
}

type U int

const K = 1

var V = 2

func F() {}
