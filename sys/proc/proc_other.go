//go:build !linux && !darwin && !windows

package proc

import (
	"context"
	"fmt"
)

type groupSys struct{}

func (groupSys) close() error { return nil }

func list(context.Context) ([]Process, error) { return nil, ErrUnsupported }

func find(int) (Process, error) { return Process{}, ErrUnsupported }

func cwd(int) (string, error) { return "", ErrUnsupported }

func sendSignal(Process, bool) error { return ErrUnsupported }

func signalCheck(Process) error { return ErrUnsupported }

func (g *Group) start() error { return fmt.Errorf("proc: start: %w", ErrUnsupported) }

func (g *Group) members([]Process) []Process { return nil }

func (g *Group) headExited() {
	g.mu.Lock()
	g.exited = true
	g.mu.Unlock()
}

func waitHead(int) bool { return false }

func (g *Group) signalGroup(bool) {}
