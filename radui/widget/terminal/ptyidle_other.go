//go:build !linux

package terminal

import "errors"

func waitsForKey(int) (string, bool) { return "", false }

func signalSize(int) error { return errors.ErrUnsupported }
