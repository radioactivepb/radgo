//go:build !windows && !(linux && (amd64 || arm64)) && !(darwin && arm64)

package gpu

func (r *Renderer) setup() {}
