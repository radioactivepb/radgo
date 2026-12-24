//go:build !linux || !(amd64 || arm64)

package gpu

func (r *Renderer) setup() {}
