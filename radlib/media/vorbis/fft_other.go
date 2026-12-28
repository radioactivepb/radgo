//go:build !amd64 && !arm64

package vorbis

func butterflies(z, w []cpx) { butterfliesGo(z, w) }
