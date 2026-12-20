package app

import "example.com/lib"

func Get() lib.T { return lib.T{} }

type W struct{ F lib.T }

func Pick() lib.U { return lib.U{} }
