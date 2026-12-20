//go:build !darwin && !windows

package keyring

func openNative() (native, error) { return nil, nil }
