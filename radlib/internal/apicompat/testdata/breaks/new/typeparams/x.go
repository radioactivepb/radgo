package typeparams

func Add[T, U any](x T) {}

func Drop(x int) {}

type Box[T, U any] struct{ V T }

type AddParam[T any] = int
type DropParam[T any] = []T
type Tight[T comparable] = []T
type Loose[T any] = []T
type Same[U any] = []U
