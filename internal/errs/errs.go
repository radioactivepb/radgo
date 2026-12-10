// Package errs holds small error helpers shared by radlib-go packages.
package errs

import "errors"

type unsupported string

func (e unsupported) Error() string { return string(e) }

// Is reports whether target is errors.ErrUnsupported.
func (e unsupported) Is(target error) bool { return target == errors.ErrUnsupported }

// Unsupported returns an error with exactly the given text that matches
// errors.ErrUnsupported under errors.Is. Package sentinels use it so their
// message stays unchanged: var ErrUnsupported = errs.Unsupported("pkg: ...").
func Unsupported(text string) error { return unsupported(text) }
