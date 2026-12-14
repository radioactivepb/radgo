//go:build !unix && !windows

package trash

func move(abs string) error { return ErrUnsupported }
