//go:build !linux && !darwin

package lineedit

// suspend does nothing: Ctrl+Z suspends programs only on Unix.
func (e *Editor) suspend() {}
