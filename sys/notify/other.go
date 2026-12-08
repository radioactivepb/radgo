//go:build !unix

package notify

func open(Options, func(Event)) (backend, Backend, error) { return nil, "", ErrUnavailable }
