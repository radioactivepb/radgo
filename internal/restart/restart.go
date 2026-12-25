// Package restart ends the processes that the library itself has started
// before app/update puts a new program in the place of the running one. That
// keeps the process and with it the children, but doesn't know of them:
// nobody would wait for them, and each would stay in the system's list of
// processes until the new program ends.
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
