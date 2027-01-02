package typeparams

func Add[T any](x T) {}

func Drop[T any](x T) {}

type Box[T any] struct{ V T }

type AddParam = int
type DropParam[T, U any] = []T
type Tight[T any] = []T
type Loose[T comparable] = []T
type Same[T any] = []T
