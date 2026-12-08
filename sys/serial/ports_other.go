//go:build !windows && !darwin && !linux

package serial

func ports() ([]string, error) { return nil, ErrUnsupported }
