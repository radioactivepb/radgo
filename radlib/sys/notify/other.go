//go:build !unix && !windows

package notify

import "context"

func open(context.Context, Options, func(Event)) (backend, Backend, error) {
	return nil, "", ErrUnavailable
}
