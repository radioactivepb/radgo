package constraint

// Num is tightened (a break), Wide loosened (compatible).
type Num interface{ ~int }

type Wide interface{ ~int | ~float64 }

type num interface{ ~int }

func Tight[T comparable](x T) {}
func Loose[T any](x T)        {}
func Named[T Num](x T)        {}
func Hidden[T num](x T)       {}
func Method[T any](x T)       {}
