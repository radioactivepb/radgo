package signature

type T struct{}

func F(n int64) error      { return nil }
func (T) M(s string) error { return nil }
func V(xs []int)           {}

type Left = int
type Right = int

func Embed() struct{ Right }   { return struct{ Right }{} }
func Named() struct{ X Right } { return struct{ X Right }{} }
