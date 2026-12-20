package power

import (
	"reflect"
	"testing"
	"time"
	"unsafe"
)

func TestStatusFrom(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   systemPowerStatus
		want Status
	}{
		{"desktop, no battery", systemPowerStatus{1, 128, 255, 0, 0xFFFFFFFF, 0xFFFFFFFF}, Status{Percent: -1}},
		{"unknown battery", systemPowerStatus{255, 255, 255, 0, 0xFFFFFFFF, 0xFFFFFFFF}, Status{Percent: -1}},
		{"on battery", systemPowerStatus{0, 1, 73, 0, 5400, 0xFFFFFFFF}, Status{OnBattery: true, Percent: 73,
			Batteries: []Battery{{Name: "System battery", Percent: 73, State: Discharging, TimeToEmpty: 90 * time.Minute}}}},
		{"on battery, saver on, time unknown", systemPowerStatus{0, 2, 15, 1, 0xFFFFFFFF, 0xFFFFFFFF}, Status{OnBattery: true, Percent: 15, PowerSaver: true,
			Batteries: []Battery{{Name: "System battery", Percent: 15, State: Discharging}}}},
		{"charging", systemPowerStatus{1, 8 | 1, 80, 0, 0xFFFFFFFF, 0xFFFFFFFF}, Status{Percent: 80,
			Batteries: []Battery{{Name: "System battery", Percent: 80, State: Charging}}}},
		{"full", systemPowerStatus{1, 1, 100, 0, 0xFFFFFFFF, 0xFFFFFFFF}, Status{Percent: 100,
			Batteries: []Battery{{Name: "System battery", Percent: 100, State: Full}}}},
		{"held by a charge limit", systemPowerStatus{1, 1, 80, 0, 0xFFFFFFFF, 0xFFFFFFFF}, Status{Percent: 80,
			Batteries: []Battery{{Name: "System battery", Percent: 80, State: NotCharging}}}},
		{"plugged in, no battery, saver on", systemPowerStatus{1, 128, 255, 1, 0, 0}, Status{Percent: -1, PowerSaver: true}},
	} {
		if got := statusFrom(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: statusFrom = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// TestWindowsLayouts pins SYSTEM_POWER_STATUS and REASON_CONTEXT on 32-
// and 64-bit targets (GOARCH=386 go test checks the 32-bit column).
func TestWindowsLayouts(t *testing.T) {
	if n := unsafe.Sizeof(systemPowerStatus{}); n != 12 {
		t.Errorf("SYSTEM_POWER_STATUS is %d bytes, want 12", n)
	}
	var rc reasonContext
	want, wantOff := uintptr(32), uintptr(8)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		want = 24
	}
	if n := unsafe.Sizeof(rc); n != want {
		t.Errorf("REASON_CONTEXT is %d bytes, want %d", n, want)
	}
	if o := unsafe.Offsetof(rc.reason); o != wantOff {
		t.Errorf("SimpleReasonString at %d, want %d", o, wantOff)
	}
}

func TestWakeTracker(t *testing.T) {
	var w wakeTracker
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	if !w.resume(t0) {
		t.Error("a resume with no suspend seen was not reported")
	}
	if w.resume(t0.Add(time.Second)) {
		t.Error("the second resume message of a wake was reported")
	}
	w.suspend()
	if !w.resume(t0.Add(time.Hour)) {
		t.Error("the first resume after a suspend was not reported")
	}
	if w.resume(t0.Add(time.Hour + 2*time.Second)) {
		t.Error("PBT_APMRESUMESUSPEND after PBT_APMRESUMEAUTOMATIC was reported")
	}
	// A wake with no PBT_APMSUSPEND before it (critical-battery
	// hibernate) is still a wake.
	if !w.resume(t0.Add(3 * time.Hour)) {
		t.Error("a later wake without a suspend message was not reported")
	}
}
