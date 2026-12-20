package darwin

// buildClass runs the steps of defining a class at run time: alloc
// allocates the class pair, fill adds its protocols and
// methods, and register registers it. If fill fails, the pair, which
// was never registered, is handed to dispose (objc_disposeClassPair) so
// that it does not leak and its name is free for a later attempt. It
// has no build tag so that it is tested on every platform.
func buildClass(alloc func() (uintptr, error), fill func(cls uintptr) error, register, dispose func(cls uintptr)) (uintptr, error) {
	cls, err := alloc()
	if err != nil {
		return 0, err
	}
	if err := fill(cls); err != nil {
		dispose(cls)
		return 0, err
	}
	register(cls)
	return cls, nil
}
