package ifacegained

type I interface{ M() }

type S interface {
	M()
	s()
}
