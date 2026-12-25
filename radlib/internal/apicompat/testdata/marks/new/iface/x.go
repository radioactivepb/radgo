package iface

type I interface {
	A()
	// Experimental: new.
	B(string)
}

// Experimental: new.
type J interface{ B(string) }

// Experimental: new.
type Extra interface{ E(string) }

type P interface{ Extra }

type Q interface {
	// Experimental: new.
	S(string)
	sealed()
}

type Old interface{ M() }

type Sealed interface {
	Old
	sealed()
}

type Base struct{}

func (Base) Foo() {}

type hid = Base

type T struct{ hid }
