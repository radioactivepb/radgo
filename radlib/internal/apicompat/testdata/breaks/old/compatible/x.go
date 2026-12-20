package compatible

type T struct{ A int }

func (T) M() {}

type S interface {
	M()
	s()
}
