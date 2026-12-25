// Package restart ends the helper processes of radui/gfx/gpu before
// app/update puts a new program in the place of the running one. The process
// stays the same then and keeps its children, which the new program doesn't
// know of: nobody would wait for them, and each would stay in the system's
// list of processes until that program ends too. It is for processes that an
// app doesn't see; what it has started itself is its own to end.
package restart

import (
	"slices"
	"sync"
	"time"
)

// limit is how long Run waits for a child to end. One that hangs in the
// system's kernel may never.
const limit = 2 * time.Second

type child struct {
	kill func()
	done <-chan struct{}
}

var (
	mu       sync.Mutex
	children []child
)

// Start calls start, which starts a process. If that works, Run will call
// kill and wait until done is closed, which must be after the process was
// waited for.
func Start(start func() error, kill func(), done <-chan struct{}) error {
	mu.Lock()
	defer mu.Unlock()
	children = slices.DeleteFunc(children, child.ended)
	if err := start(); err != nil {
		return err
	}
	children = append(children, child{kill, done})
	return nil
}

func (c child) ended() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// Run ends what Start has started and calls exec, which returns only if it
// fails. Nothing is started meanwhile.
func Run(exec func() error) error {
	mu.Lock()
	defer mu.Unlock()
	for _, c := range children {
		if !c.ended() {
			c.kill()
		}
	}
	t := time.NewTimer(limit)
	defer t.Stop()
	for _, c := range children {
		select {
		case <-c.done:
		case <-t.C:
			return exec()
		}
	}
	return exec()
}
