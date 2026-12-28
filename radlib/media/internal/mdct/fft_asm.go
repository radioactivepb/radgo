//go:build amd64 || arm64

package mdct

// butterflies is butterfliesGo.
//
//go:noescape
func butterflies(z, w []Cpx)
