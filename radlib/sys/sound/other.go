//go:build !unix && !windows

package sound

import (
	"context"
	"errors"
	"fmt"
)

var errSystem = fmt.Errorf("sound: no output on this system: %w", errors.ErrUnsupported)

func openBackend(context.Context, config, *events) (backend, error) { return nil, errSystem }
func listDevices(context.Context) ([]Device, error)                 { return nil, errSystem }
func watchDevices(context.Context, func([]Device)) error            { return errSystem }
