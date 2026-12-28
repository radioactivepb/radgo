//go:build !amd64 && !arm64

package mdct

func butterflies(z, w []Cpx) { butterfliesGo(z, w) }
