package elevate

import "errors"

// errPipe: Plan 9 has no error numbers. The package only compiles there.
var errPipe = errors.New("broken pipe")
