package typeparams

func Add[T any](x T) {}

func Drop[T any](x T) {}

type Box[T any] struct{ V T }
