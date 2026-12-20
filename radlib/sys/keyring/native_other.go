//go:build !darwin

package keyring

func openNative() (native, error) { return nil, nil }
