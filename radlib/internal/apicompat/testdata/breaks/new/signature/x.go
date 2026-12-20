package signature

type T struct{}

func F(n int64) error      { return nil }
func (T) M(s string) error { return nil }
func V(xs []int)           {}
