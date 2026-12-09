package constraint

// Num is tightened (a break), Wide loosened (compatible).
type Num interface{ ~int | ~float64 }

type Wide interface{ ~int }

type num interface{ ~int | ~float64 }

func Tight[T any](x T)                           {}
func Loose[T comparable](x T)                    {}
func Named[T Num](x T)                           {}
func Hidden[T num](x T)                          {}
func Method[T interface{ String() string }](x T) {}
