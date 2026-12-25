//go:build darwin

package power

import (
	"context"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

func loadIOKit() error {
	if err := objc.Framework("IOKit"); err != nil {
		return ErrUnsupported
	}
	return nil
}

// Read returns the power status from IOKit's power sources.
func Read(ctx context.Context) (Status, error) {
	st := Status{Percent: -1}
	if err := loadIOKit(); err != nil {
		return st, err
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	blob, _ := objc.CallFunc("IOPSCopyPowerSourcesInfo")
	if blob == 0 {
		return st, nil
	}
	defer objc.ID(blob).Release()
	list, _ := objc.CallFunc("IOPSCopyPowerSourcesList", blob)
	if list == 0 {
		return st, nil
	}
	defer objc.ID(list).Release()
	var caps []float64
	for _, ps := range objc.ID(list).Items() {
		d, _ := objc.CallFunc("IOPSGetPowerSourceDescription", blob, ps)
		if d == 0 {
			continue
		}
		desc := objc.ID(d)
		get := func(k string) objc.ID { return desc.Send("objectForKey:", objc.String(k)) }
		if get("Type").GoString() != "InternalBattery" {
			continue
		}
		// intValue is a C int: only the low 32 bits of the result are
		// defined.
		cur := float64(int32(get("Current Capacity").Send("intValue")))
		maxc := float64(int32(get("Max Capacity").Send("intValue")))
		b := Battery{Name: get("Name").GoString()}
		if maxc > 0 {
			b.Percent = min(100, 100*cur/maxc)
		}
		ac := get("Power Source State").GoString() == "AC Power"
		switch {
		case get("Is Charging").SendBool("boolValue"):
			b.State = Charging
		case get("Is Charged").SendBool("boolValue"):
			b.State = Full
		case ac:
			b.State = NotCharging
		default:
			b.State = Discharging
		}
		if !ac {
			st.OnBattery = true
		}
		if m := int32(get("Time to Empty").Send("intValue")); m > 0 && b.State == Discharging {
			b.TimeToEmpty = time.Duration(m) * time.Minute
		}
		if m := int32(get("Time to Full Charge").Send("intValue")); m > 0 && b.State == Charging {
			b.TimeToFull = time.Duration(m) * time.Minute
		}
		st.Batteries = append(st.Batteries, b)
		caps = append(caps, maxc)
	}
	combine(&st, caps)
	if pi := objc.Class("NSProcessInfo").Send("processInfo"); pi.RespondsTo("isLowPowerModeEnabled") {
		st.PowerSaver = pi.SendBool("isLowPowerModeEnabled")
	}
	return st, nil
}

// Inhibit takes an IOKit power assertion until release is called.
// reason is shown in Activity Monitor and pmset -g assertions. ctx
// bounds only the call; the inhibition lasts until release.
func Inhibit(ctx context.Context, what Inhibition, reason string) (release func(), err error) {
	if err := loadIOKit(); err != nil {
		return nil, err
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	typ := "PreventUserIdleDisplaySleep"
	if what == InhibitSleep {
		typ = "PreventUserIdleSystemSleep"
	}
	var id uint32
	r, err := objc.CallFunc("IOPMAssertionCreateWithName", objc.String(typ), uint32(255), objc.String(reason), unsafe.Pointer(&id))
	if err != nil {
		return nil, err
	}
	if int32(r) != 0 {
		return nil, fmt.Errorf("power: IOPMAssertionCreateWithName: %#x", uint32(r))
	}
	// Once: the ID of a released assertion is not this caller's any more.
	return sync.OnceFunc(func() { objc.CallFunc("IOPMAssertionRelease", id) }), nil
}

// sleepEvents has no source on macOS without a run loop; resumption is
// still found from the clocks.
func sleepEvents(context.Context) (<-chan bool, func()) { return nil, func() {} }
