package signature

type T struct{}

func F(n int) error  { return nil }
func (T) M(s string) {}
func V(xs ...int)    {}
