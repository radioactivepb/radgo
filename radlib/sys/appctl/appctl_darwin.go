package appctl

import (
	"context"
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

const (
	// NSApplicationActivationOptions: all windows, and, before macOS 14,
	// also when another application is in use.
	activateAllWindows        = 1 << 0
	activateIgnoringOtherApps = 1 << 1

	// The Apple event a click on the Dock icon sends: 'aevt' 'rapp'.
	coreEventClass    = uint32('a'<<24 | 'e'<<16 | 'v'<<8 | 't')
	reopenApplication = uint32('r'<<24 | 'a'<<16 | 'p'<<8 | 'p')
	sendNoReply       = uint64(1) // NSAppleEventSendNoReply
	// NSAppleEventSendDoNotPromptForUserConsent: where the event would need
	// the person's permission to control the application, leave it out
	// rather than ask and wait.
	sendNoPrompt = uint64(0x20000)
)

// running returns the NSRunningApplication of pid. The caller holds an
// autorelease pool.
func running(pid int) (objc.ID, error) {
	app := objc.Class("NSRunningApplication").Send("runningApplicationWithProcessIdentifier:", int32(pid))
	if app == 0 {
		return 0, fmt.Errorf("appctl: process %d: %w", pid, ErrNoApp)
	}
	return app, nil
}

// withApp calls f with the application of pid inside an autorelease pool.
func withApp(pid int, f func(app objc.ID) error) error {
	if err := objc.Framework("AppKit"); err != nil {
		return fmt.Errorf("appctl: %w", err)
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	app, err := running(pid)
	if err != nil {
		return err
	}
	return f(app)
}

func askQuit(_ context.Context, pid int) error {
	return withApp(pid, func(app objc.ID) error {
		if !app.SendBool("terminate") {
			return fmt.Errorf("appctl: quit process %d: %w", pid, ErrRefused)
		}
		return nil
	})
}

func bringToFront(_ context.Context, pid int) error {
	return withApp(pid, func(app objc.ID) error {
		// Activation alone does not bring back a window the person closed.
		// The reopen event does; it is best effort, so its result is not
		// looked at.
		target := objc.Class("NSAppleEventDescriptor").Send("descriptorWithProcessIdentifier:", int32(pid))
		event := objc.Class("NSAppleEventDescriptor").Send(
			"appleEventWithEventClass:eventID:targetDescriptor:returnID:transactionID:",
			coreEventClass, reopenApplication, target, int32(-1), int32(0))
		event.Send("sendEventWithOptions:timeout:error:", sendNoReply|sendNoPrompt, 5.0, objc.ID(0))
		if !app.SendBool("activateWithOptions:", uint64(activateAllWindows|activateIgnoringOtherApps)) {
			return fmt.Errorf("appctl: activate process %d: %w", pid, ErrRefused)
		}
		return nil
	})
}
