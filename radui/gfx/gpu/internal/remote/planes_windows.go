package remote

import (
	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

const opPlanes = opClose + 1

// lendable returns what gives the helper the memory p.
func lendable(p vidframe.Shared) (h handle, done func(), err error) {
	return handle(p.Handle), func() {}, nil
}

// lent returns the vidframe.Shared.Handle that a token stands for. The
// textures made of it hold the memory.
func (s *Server) lent(token uint64) (h uintptr, done func(), err error) {
	x, err := s.link.take(token)
	return uintptr(x), func() { _ = win32.CloseHandle(x) }, err
}
