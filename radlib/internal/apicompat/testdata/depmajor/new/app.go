package app

import "example.com/lib/v2"

func Get() lib.T { return lib.T{} }

type W struct{ F lib.T }

func Pick() lib.V { return lib.V{} }
