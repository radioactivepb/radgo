//go:build !linux && !darwin && !windows

package volume

func list() ([]Volume, error) { return nil, ErrUnsupported }

func spaceOf(path string) (Space, error) { return Space{}, ErrUnsupported }
