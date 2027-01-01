//go:build !linux || !(amd64 || arm64)

package decode

func components() []Component { return nil }
