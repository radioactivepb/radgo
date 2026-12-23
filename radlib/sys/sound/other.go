//go:build !unix && !windows

package sound

import (
	"context"
	"errors"
	"fmt"
)

var errSystem = fmt.Errorf("%w: %w on this system", ErrNoDevice, errors.ErrUnsupported)

const systemMinLatency = 0

func openBackend(context.Context, config, *events) (backend, error) { return nil, errSystem }
func listDevices(context.Context) ([]Device, error)                 { return nil, errSystem }
func watchDevices(context.Context, func([]Device)) error            { return errSystem }
