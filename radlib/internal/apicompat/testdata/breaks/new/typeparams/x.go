package typeparams

func Add[T, U any](x T) {}

func Drop(x int) {}

type Box[T, U any] struct{ V T }
