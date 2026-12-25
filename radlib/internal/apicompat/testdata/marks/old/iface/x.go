package iface

type I interface {
	A()
	// Experimental: new.
	B(int)
	// Experimental: new.
	Gone()
}

// Experimental: new.
type J interface{ B(int) }

// Experimental: new.
type Extra interface{ E(int) }

type P interface{ Extra }

type Q interface {
	// Experimental: new.
	S(int)
	sealed()
}

type Old interface{ M() }

type Sealed interface{ sealed() }

type Base struct{}

func (Base) Foo() {}

type T struct{}
