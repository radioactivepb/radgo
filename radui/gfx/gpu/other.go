//go:build !windows && !(linux && (amd64 || arm64))

package gpu

func (r *Renderer) setup() {}
