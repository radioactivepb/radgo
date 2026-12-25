package added

type T struct{}

type Base struct{}

type hidden struct{}

type Outer struct {
	Base
	hidden
}

type Holder struct{}
