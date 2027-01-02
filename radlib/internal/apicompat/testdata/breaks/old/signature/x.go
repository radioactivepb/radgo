package signature

type T struct{}

func F(n int) error  { return nil }
func (T) M(s string) {}
func V(xs ...int)    {}

type Left = int
type Right = int

func Embed() struct{ Left }   { return struct{ Left }{} }
func Named() struct{ X Left } { return struct{ X Left }{} }
