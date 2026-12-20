package power

import "time"

// The Windows backend (windows.go) keeps the helpers that do not call
// Windows here, so they build and are tested everywhere.

// systemPowerStatus is SYSTEM_POWER_STATUS.
type systemPowerStatus struct {
	acLineStatus        uint8  // 0 offline, 1 online, 255 unknown
	batteryFlag         uint8  // 1 high, 2 low, 4 critical, 8 charging, 128 no battery, 255 unknown
	batteryLifePercent  uint8  // 0 to 100, 255 unknown
	systemStatusFlag    uint8  // 1: battery saver is on
	batteryLifeTime     uint32 // seconds left, 0xFFFFFFFF unknown
	batteryFullLifeTime uint32
}

// statusFrom maps SYSTEM_POWER_STATUS to a Status: one combined battery,
// named "System battery", or none.
func statusFrom(s systemPowerStatus) Status {
	st := Status{Percent: -1, OnBattery: s.acLineStatus == 0, PowerSaver: s.systemStatusFlag&1 != 0}
	if s.batteryFlag == 255 || s.batteryFlag&128 != 0 || s.batteryLifePercent > 100 {
		// No battery, or nothing known about it.
		return st
	}
	b := Battery{Name: "System battery", Percent: float64(s.batteryLifePercent)}
	switch {
	case s.batteryFlag&8 != 0:
		b.State = Charging
	case s.acLineStatus == 0:
		b.State = Discharging
	case s.acLineStatus == 1 && s.batteryLifePercent == 100:
		b.State = Full
	case s.acLineStatus == 1:
		b.State = NotCharging
	}
	if st.OnBattery && s.batteryLifeTime != 0xFFFFFFFF {
		b.TimeToEmpty = time.Duration(s.batteryLifeTime) * time.Second
	}
	st.Percent = b.Percent
	st.Batteries = []Battery{b}
	return st
}

// reasonContext is REASON_CONTEXT with a simple reason string. The
// string pointer overlays the Detailed member's HMODULE; the padding
// gives the union the size of Detailed (a pointer, two ULONGs and a
// pointer).
type reasonContext struct {
	version uint32
	flags   uint32
	reason  *uint16
	_       uint32
	_       uint32
	_       uintptr
}

// wakeTracker turns WM_POWERBROADCAST's resume messages into one
// Resumed per wake: Windows sends PBT_APMRESUMEAUTOMATIC on every wake
// and PBT_APMRESUMESUSPEND as well when a user woke it. Windows does not
// always send PBT_APMSUSPEND first (a hibernate on critical battery,
// Modern Standby), so a resume message also counts as a new wake when the
// last one came more than resumePair ago.
type wakeTracker struct {
	resumed bool
	at      time.Time
}

// resumePair is how far apart the two resume messages of one wake may be.
const resumePair = 30 * time.Second

// suspend records PBT_APMSUSPEND; Sleeping is always sent.
func (w *wakeTracker) suspend() { w.resumed = false }

// resume records a resume message at now and reports whether it is the
// first of this wake.
func (w *wakeTracker) resume(now time.Time) bool {
	first := !w.resumed || now.Sub(w.at) > resumePair
	w.resumed, w.at = true, now
	return first
}
