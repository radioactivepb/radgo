//go:build windows

package power

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	kernel32                              = win32.NewDLL("kernel32.dll")
	procGetSystemPowerStatus              = kernel32.Proc("GetSystemPowerStatus")
	procPowerCreateRequest                = kernel32.Proc("PowerCreateRequest")
	procPowerSetRequest                   = kernel32.Proc("PowerSetRequest")
	procPowerClearRequest                 = kernel32.Proc("PowerClearRequest")
	user32                                = win32.NewDLL("user32.dll")
	procRegisterSuspendResumeNotification = user32.Proc("RegisterSuspendResumeNotification")
	procUnregisterSuspendResumeNotif      = user32.Proc("UnregisterSuspendResumeNotification")
	procRegisterPowerSettingNotification  = user32.Proc("RegisterPowerSettingNotification")
	procUnregisterPowerSettingNotif       = user32.Proc("UnregisterPowerSettingNotification")
)

const (
	powerRequestContextVersion      = 0 // POWER_REQUEST_CONTEXT_VERSION
	powerRequestContextSimpleString = 1 // POWER_REQUEST_CONTEXT_SIMPLE_STRING
	powerRequestDisplayRequired     = 0 // PowerRequestDisplayRequired
	powerRequestSystemRequired      = 1 // PowerRequestSystemRequired

	wmPowerBroadcast         = 0x0218 // WM_POWERBROADCAST
	pbtAPMSuspend            = 0x0004
	pbtAPMResumeSuspend      = 0x0007
	pbtAPMResumeAutomatic    = 0x0012
	pbtAPMPowerStatusChange  = 0x000A
	pbtPowerSettingChange    = 0x8013
	deviceNotifyWindowHandle = 0
)

// The power settings whose changes Watch reads at once.
var powerSettings = []win32.GUID{
	{Data1: 0x5d3e9a59, Data2: 0xe9d5, Data3: 0x4b00, Data4: [8]byte{0xa6, 0xbd, 0xff, 0x34, 0xff, 0x51, 0x65, 0x48}}, // GUID_ACDC_POWER_SOURCE
	{Data1: 0xa7ad8041, Data2: 0xb45a, Data3: 0x4cae, Data4: [8]byte{0x87, 0xa3, 0xee, 0xcb, 0xb4, 0x68, 0xa9, 0xe1}}, // GUID_BATTERY_PERCENTAGE_REMAINING
	{Data1: 0xe00958c0, Data2: 0xc213, Data3: 0x4ace, Data4: [8]byte{0xac, 0x77, 0xfe, 0xcc, 0xed, 0x2e, 0xee, 0xa5}}, // GUID_POWER_SAVING_STATUS
}

func init() {
	changeEvents = windowsChangeEvents
	monoCountsSleep = true
}

// Read returns the power state from GetSystemPowerStatus: one combined
// battery, or none.
func Read(context.Context) (Status, error) {
	var s systemPowerStatus
	if r, _, err := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&s))); r == 0 {
		return Status{Percent: -1}, fmt.Errorf("power: GetSystemPowerStatus: %w", err)
	}
	return statusFrom(s), nil
}

// Inhibit keeps the display on (InhibitIdle) or the system awake
// (InhibitSleep) through a power request with reason as its text, which
// "powercfg /requests" shows. Release ends it. ctx bounds only the call;
// the inhibition lasts until release.
func Inhibit(_ context.Context, what Inhibition, reason string) (release func(), err error) {
	if reason == "" {
		reason = filepath.Base(os.Args[0])
	}
	text, err := syscall.UTF16PtrFromString(reason)
	if err != nil {
		return nil, fmt.Errorf("power: %w", err)
	}
	rc := reasonContext{version: powerRequestContextVersion, flags: powerRequestContextSimpleString, reason: text}
	r, _, e := procPowerCreateRequest.Call(uintptr(unsafe.Pointer(&rc)))
	if syscall.Handle(r) == syscall.InvalidHandle || r == 0 {
		if procPowerCreateRequest.Find() != nil {
			return nil, ErrUnsupported
		}
		return nil, fmt.Errorf("power: PowerCreateRequest: %w", e)
	}
	h := syscall.Handle(r)
	types := []uintptr{powerRequestSystemRequired}
	if what == InhibitIdle {
		// The display on and, with it, the system awake.
		types = []uintptr{powerRequestDisplayRequired, powerRequestSystemRequired}
	}
	var set []uintptr
	for _, t := range types {
		if ok, _, e := procPowerSetRequest.Call(uintptr(h), t); ok == 0 {
			for _, t := range set {
				procPowerClearRequest.Call(uintptr(h), t)
			}
			syscall.CloseHandle(h)
			return nil, fmt.Errorf("power: PowerSetRequest: %w", e)
		}
		set = append(set, t)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for _, t := range set {
				procPowerClearRequest.Call(uintptr(h), t)
			}
			syscall.CloseHandle(h)
		})
	}, nil
}

// powerWindow starts a hidden window that hears WM_POWERBROADCAST and
// passes it to on. register runs on its thread and returns the function
// that undoes it.
func powerWindow(on func(wp uintptr), register func(hwnd uintptr) func()) func() {
	w, err := winshell.Start(0, func(msg uint32, wp, lp uintptr) (uintptr, bool) {
		if msg == wmPowerBroadcast {
			on(wp)
			return 1, true // TRUE: grant any request
		}
		return 0, false
	})
	if err != nil {
		return nil
	}
	var undo func()
	w.Call(context.Background(), func() error {
		undo = register(uintptr(w.HWND()))
		return nil
	})
	return func() {
		w.Close(func() {
			if undo != nil {
				undo()
			}
		})
	}
}

// sleepEvents reports PBT_APMSUSPEND as true and the first resume message
// of each wake as false.
func sleepEvents(context.Context) (<-chan bool, func()) {
	ch := make(chan bool, 4)
	send := func(b bool) {
		select {
		case ch <- b:
		default:
		}
	}
	var wake wakeTracker // used on the window's thread only
	stop := powerWindow(func(wp uintptr) {
		switch wp {
		case pbtAPMSuspend:
			wake.suspend()
			send(true)
		case pbtAPMResumeAutomatic, pbtAPMResumeSuspend:
			if wake.resume(wp == pbtAPMResumeAutomatic) {
				send(false)
			}
		}
	}, func(hwnd uintptr) func() {
		// Top-level windows get the suspend and resume broadcasts
		// anyway; registering also asks for them on systems with
		// Modern Standby.
		h, _, _ := procRegisterSuspendResumeNotification.Call(hwnd, deviceNotifyWindowHandle)
		return func() {
			if h != 0 {
				procUnregisterSuspendResumeNotif.Call(h)
			}
		}
	})
	if stop == nil {
		return nil, func() {}
	}
	return ch, stop
}

// windowsChangeEvents kicks Watch when the power source, the battery
// level or battery saver changes.
func windowsChangeEvents(context.Context) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	stop := powerWindow(func(wp uintptr) {
		if wp == pbtPowerSettingChange || wp == pbtAPMPowerStatusChange {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}, func(hwnd uintptr) func() {
		var hs []uintptr
		for i := range powerSettings {
			h, _, _ := procRegisterPowerSettingNotification.Call(hwnd,
				uintptr(unsafe.Pointer(&powerSettings[i])), deviceNotifyWindowHandle)
			if h != 0 {
				hs = append(hs, h)
			}
		}
		return func() {
			for _, h := range hs {
				procUnregisterPowerSettingNotif.Call(h)
			}
		}
	})
	if stop == nil {
		return nil, func() {}
	}
	return ch, stop
}
