//go:build !linux && !darwin && !windows

package proc

import (
	"fmt"
	"os/exec"
)

func detach(*exec.Cmd) error { return fmt.Errorf("proc: start detached: %w", ErrUnsupported) }
