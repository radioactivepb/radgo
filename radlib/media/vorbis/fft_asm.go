//go:build amd64 || arm64

package vorbis

// butterflies is butterfliesGo.
//
//go:noescape
func butterflies(z, w []cpx)
