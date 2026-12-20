package app

import "example.com/lib"

func Sum[T lib.Num](xs ...T) T { var z T; return z }

func Get() lib.T { return lib.T{} }
