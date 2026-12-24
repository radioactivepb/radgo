package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"syscall"
	"time"
	"unsafe"
)

// The manage side of User scope on Windows: logon tasks.

// Results the Task Scheduler gives in place of an exit code.
const (
	schedSTaskRunning    = 0x00041301
	schedSTaskHasNotRun  = 0x00041303
	schedSTaskTerminated = 0x00041306
)

var (
	procCreateEventW           = kernel32.Proc("CreateEventW")
	procOpenEventW             = kernel32.Proc("OpenEventW")
	procSetEvent               = kernel32.Proc("SetEvent")
	procResetEvent             = kernel32.Proc("ResetEvent")
	procWaitForMultipleObjects = kernel32.Proc("WaitForMultipleObjects")
)

// The events through which Stop and Reload reach Run. Local names are per
// logon session, and an event made without a security descriptor opens
// only to its user, the system and (from an elevated program)
// administrators: other users cannot signal it. A call from another
// session of the same user does not reach it either.
func stopEventName(key string) string   { return `Local\radgo-service-stop-` + key }
func reloadEventName(key string) string { return `Local\radgo-service-reload-` + key }

// signalEvent sets the event name and reports whether it exists.
func signalEvent(name string) bool {
	p, err := utf16p(name)
	if err != nil {
		return false
	}
	const eventModifyState = 0x0002
	h, _, _ := procOpenEventW.Call(eventModifyState, 0, uintptr(unsafe.Pointer(p)))
	if h == 0 {
		return false
	}
	defer procCloseHandle.Call(h)
	r, _, _ := procSetEvent.Call(h)
	return r != 0
}

// signalEvents sets every event of the keys that exists, and reports
// whether there was one.
func signalEvents(name func(key string) string, keys []string) bool {
	found := false
	for _, k := range keys {
		if signalEvent(name(k)) {
			found = true
		}
	}
	return found
}

func userSID() (string, error) {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", fmt.Errorf("service: reading the user: %w", err)
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("service: reading the user: %w", err)
	}
	return u.User.Sid.String()
}

// withTask runs f with the user's task for the service name, which is nil
// when there is none.
func withTask(name string, f func(folder, task unsafe.Pointer, full string) error) error {
	sid, err := userSID()
	if err != nil {
		return err
	}
	full := taskName(name, sid)
	return withTaskFolder(func(folder unsafe.Pointer) error {
		task, err := getTask(folder, full)
		if err != nil && !errors.Is(err, ErrNotInstalled) {
			return err
		}
		defer release(task)
		return f(folder, task, full)
	})
}

func definition(task unsafe.Pointer) (readTask, error) {
	text, err := taskXMLText(task)
	if err != nil {
		return readTask{}, err
	}
	return parseTaskXML(text)
}

// ownTask is definition for a task this package may change.
func ownTask(task unsafe.Pointer, full string) (readTask, error) {
	d, err := definition(task)
	if err == nil && !d.own {
		err = fmt.Errorf("%w: task %s", ErrExists, full)
	}
	return d, err
}

func installTask(ctx context.Context, c *Config) error {
	if err := checkTaskConfig(c); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sid, err := userSID()
	if err != nil {
		return err
	}
	return withTask(c.Name, func(folder, task unsafe.Pointer, full string) error {
		var running []string
		if task != nil {
			d, err := ownTask(task, full)
			if err != nil {
				return err
			}
			state, err := taskLong(task, taskGetState)
			if err != nil {
				return err
			}
			if state == taskStateRunning || state == taskStateQueued {
				running = d.keys
			}
		}
		text, err := logonTaskXML(c, sid, running...)
		if err != nil {
			return err
		}
		return registerTask(folder, full, text)
	})
}

func uninstallTask(ctx context.Context, name string) error {
	return withTask(name, func(folder, task unsafe.Pointer, full string) error {
		if task == nil {
			return ErrNotInstalled
		}
		d, err := ownTask(task, full)
		if err != nil {
			return err
		}
		if err := stopRunningTask(ctx, task, d.keys); err != nil {
			return err
		}
		return deleteTask(folder, full)
	})
}

func startTask(ctx context.Context, name string) error {
	return withTask(name, func(_, task unsafe.Pointer, _ string) error {
		if task == nil {
			return ErrNotInstalled
		}
		state, err := taskLong(task, taskGetState)
		if err != nil || state == taskStateRunning {
			return err
		}
		before, err := taskLong(task, taskGetLastResult)
		if err != nil {
			return err
		}
		if err := runTask(task); err != nil {
			return err
		}
		// The scheduler starts the program after Run has returned. Wait a
		// little for it to run, or to say why it could not.
		const startPolls = 20
		for i := 0; i < startPolls; i++ {
			if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
				return err
			}
			state, err := taskLong(task, taskGetState)
			if err != nil || state == taskStateRunning {
				return err
			}
			result, err := taskLong(task, taskGetLastResult)
			if err != nil {
				return err
			}
			// An HRESULT or a crash. The same result as before can still be
			// the last run's, so it counts only at the end.
			if state == taskStateReady && result < 0 && (result != before || i == startPolls-1) {
				return fmt.Errorf("service: %s did not start, or failed at once: %#x", name, uint32(result))
			}
		}
		return nil // a program that ends at once still started
	})
}

func stopTask(ctx context.Context, name string) error {
	return withTask(name, func(_, task unsafe.Pointer, _ string) error {
		if task == nil {
			return ErrNotInstalled
		}
		d, err := definition(task)
		if err != nil {
			return err
		}
		return stopRunningTask(ctx, task, d.keys)
	})
}

// waitTaskEnd waits at most d for the task to stop running, and reports
// whether it has.
func waitTaskEnd(ctx context.Context, task unsafe.Pointer, d time.Duration) (bool, error) {
	for end := time.Now().Add(d); ; {
		state, err := taskLong(task, taskGetState)
		if err != nil {
			return false, err
		}
		if state != taskStateRunning && state != taskStateQueued {
			return true, nil
		}
		if time.Now().After(end) {
			return false, nil
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return false, err
		}
	}
}

// stopRunningTask asks the program to stop through its event, and ends the
// process when there is no event or it has not stopped in time.
func stopRunningTask(ctx context.Context, task unsafe.Pointer, keys []string) error {
	ended, err := waitTaskEnd(ctx, task, 0)
	if err != nil || ended {
		return err
	}
	if signalEvents(stopEventName, keys) {
		if ended, err = waitTaskEnd(ctx, task, DefaultStopTimeout); err != nil || ended {
			return err
		}
	}
	if err := endTask(task); err != nil {
		return err
	}
	for {
		if ended, err = waitTaskEnd(ctx, task, time.Second); err != nil || ended {
			return err
		}
	}
}

func reloadTask(ctx context.Context, name string) error {
	return withTask(name, func(_, task unsafe.Pointer, _ string) error {
		if task == nil {
			return ErrNotInstalled
		}
		d, err := definition(task)
		if err != nil {
			return err
		}
		// A program that has just started may not have made its events
		// yet: give it a while.
		for i := 0; ; i++ {
			state, err := taskLong(task, taskGetState)
			if err != nil {
				return err
			}
			if state != taskStateRunning && state != taskStateQueued {
				return ErrNotRunning
			}
			if len(d.keys) == 0 {
				return ErrNoReload
			}
			if signalEvents(reloadEventName, d.keys) {
				return nil
			}
			// Run makes the stop event after the reload event, so with
			// the first present the second will not come. Both may have
			// been made since the try above: try once more.
			running := slices.ContainsFunc(d.keys, func(k string) bool { return eventExists(stopEventName(k)) })
			if running || i == 50 {
				if signalEvents(reloadEventName, d.keys) {
					return nil
				}
				return ErrNoReload
			}
			if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
				return err
			}
		}
	})
}

func eventExists(name string) bool {
	p, err := utf16p(name)
	if err != nil {
		return false
	}
	const synchronize = 0x00100000
	h, _, _ := procOpenEventW.Call(synchronize, 0, uintptr(unsafe.Pointer(p)))
	if h == 0 {
		return false
	}
	procCloseHandle.Call(h)
	return true
}

func queryTask(name string) (Info, error) {
	var in Info
	err := withTask(name, func(_, task unsafe.Pointer, _ string) error {
		if task == nil {
			return nil // NotInstalled
		}
		d, err := definition(task)
		if err != nil {
			return err
		}
		state, err := taskLong(task, taskGetState)
		if err != nil {
			return err
		}
		result, err := taskLong(task, taskGetLastResult)
		if err != nil {
			return err
		}
		in.AutoStart = d.autoStart && state != taskStateDisabled
		switch state {
		case taskStateRunning:
			in.State = Running
		case taskStateQueued:
			in.State = Starting
		default:
			in.State = Stopped
			switch result {
			case schedSTaskHasNotRun, schedSTaskRunning, schedSTaskTerminated:
			default:
				in.ExitCode, in.ExitKnown = int(result), true
				if result != 0 {
					in.State = Failed
				}
			}
		}
		return nil
	})
	return in, err
}

// watchTaskEvents makes the events Stop and Reload signal for this program
// and returns channels that receive when they do. done ends the watching
// and closes the events. Without events (they could not be made), the
// channels never receive.
func watchTaskEvents(reload bool) (stop, reloads <-chan struct{}, done func()) {
	none := func() {}
	exe, err := os.Executable()
	if err != nil {
		return nil, nil, none
	}
	key := taskEventKey(append([]string{exe}, os.Args[1:]...))
	var handles []uintptr
	closeAll := func() {
		for _, h := range handles {
			procCloseHandle.Call(h)
		}
	}
	create := func(name string, manual uintptr) bool {
		var p *uint16
		if name != "" {
			if p, err = utf16p(name); err != nil {
				return false
			}
		}
		h, _, _ := procCreateEventW.Call(0, manual, 0, uintptr(unsafe.Pointer(p)))
		if h != 0 {
			handles = append(handles, h)
		}
		return h != 0
	}
	// The order in handles: quit, reload (if any), stop. The reload event
	// is made before the stop event: see reloadTask. They stay open until
	// done, so that a second Stop does not take the program, still
	// stopping, for one that cannot be asked and end it.
	ok := create("", 1)
	if ok && reload {
		ok = create(reloadEventName(key), 0)
	}
	if ok {
		// Manual reset, so that every instance of the program sees it.
		ok = create(stopEventName(key), 1)
	}
	if !ok {
		closeAll()
		return nil, nil, none
	}
	// A stop set for an instance that is still ending is not for this one.
	procResetEvent.Call(handles[len(handles)-1])
	stopc := make(chan struct{}, 1)
	reloadc := make(chan struct{}, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		n := uintptr(len(handles))
		for {
			const infinite = 0xffffffff
			r, _, _ := procWaitForMultipleObjects.Call(n, uintptr(unsafe.Pointer(&handles[0])), 0, infinite)
			switch {
			case r == 0: // quit
				return
			case r == n-1: // stop, the last
				stopc <- struct{}{} // the only send, into a buffer of one
				// It stays set, and nothing counts after it but quit.
				procWaitForMultipleObjects.Call(1, uintptr(unsafe.Pointer(&handles[0])), 0, infinite)
				return
			case r == 1:
				select {
				case reloadc <- struct{}{}:
				default:
				}
			default: // the wait failed
				return
			}
		}
	}()
	quit := handles[0]
	return stopc, reloadc, func() {
		procSetEvent.Call(quit)
		<-ended
		closeAll()
	}
}
