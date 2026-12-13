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

type kind struct {
	text   string
	parent error
}

func (e *kind) Error() string { return e.text }
func (e *kind) Unwrap() error { return e.parent }

// Kind returns an error with exactly the given text that matches parent
// under errors.Is. A package sentinel uses it to join a shared family
// without changing its message: var ErrTooLarge = errs.Kind("mp4: box
// too large", media.ErrTooLarge). Each call returns a distinct value, so
// err == ErrTooLarge still tells package sentinels apart.
func Kind(text string, parent error) error { return &kind{text, parent} }
