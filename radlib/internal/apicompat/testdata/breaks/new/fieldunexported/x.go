package fieldunexported

type T struct {
	name string
}

func (t T) Get() string { return t.name }
