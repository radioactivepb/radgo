package p

type I interface {
	M()
	m()
}

type J interface{ M() }

func Use(i I) {}
