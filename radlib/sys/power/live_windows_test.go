package power

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
)

// The live tests compare the package with WMI, .NET, WinRT and the
// system execution state on a real Windows:
//
//	RADLIB_POWER_LIVE=1 go test ./radlib/sys/power -run TestLive -v
func liveGate(t *testing.T) {
	t.Helper()
	if os.Getenv("RADLIB_POWER_LIVE") != "1" {
		t.Skip("set RADLIB_POWER_LIVE=1")
	}
}

// The script has no double quotes: they do not survive every command
// line.
const powerScript = `$ProgressPreference='SilentlyContinue'; $ErrorActionPreference='Stop'
try { [Console]::OutputEncoding=[Text.Encoding]::UTF8 } catch {}
$o=@{}
try { $o.wmi=@(Get-CimInstance -ClassName Win32_Battery | ForEach-Object { @{status=[int]$_.BatteryStatus; percent=[int]$_.EstimatedChargeRemaining; minutes=[long]$_.EstimatedRunTime} }) } catch {}
try { $o.acpi=@(Get-CimInstance -Namespace root\wmi -ClassName BatteryStatus | ForEach-Object { @{online=[bool]$_.PowerOnline; charging=[bool]$_.Charging; discharging=[bool]$_.Discharging} }) } catch {}
try { Add-Type -AssemblyName System.Windows.Forms; $p=[System.Windows.Forms.SystemInformation]::PowerStatus; $o.net=@{line=[string]$p.PowerLineStatus; percent=[double]$p.BatteryLifePercent; charge=[string]$p.BatteryChargeStatus; seconds=[int]$p.BatteryLifeRemaining} } catch {}
try { $null=[Windows.System.Power.PowerManager,Windows.System.Power,ContentType=WindowsRuntime]; $o.saver=[string][Windows.System.Power.PowerManager]::EnergySaverStatus } catch {}
ConvertTo-Json -InputObject $o -Compress -Depth 4`

type winPower struct {
	WMI *[]struct {
		Status, Percent int
		Minutes         int64
	}
	ACPI *[]struct{ Online, Charging, Discharging bool }
	Net  *struct {
		Line, Charge string
		Percent      float64 // 0 to 1
		Seconds      int     // -1 unknown
	}
	Saver string // Disabled, Off or On
}

// compare returns what differs between st and what PowerShell saw.
func (w winPower) compare(st Status) (diffs []string) {
	diff := func(f string, a ...any) { diffs = append(diffs, fmt.Sprintf(f, a...)) }
	if w.WMI != nil {
		if (len(*w.WMI) == 0) != (len(st.Batteries) == 0) {
			diff("%d batteries, Win32_Battery has %d", len(st.Batteries), len(*w.WMI))
		}
		if len(*w.WMI) == 1 && len(st.Batteries) == 1 {
			if p := (*w.WMI)[0].Percent; math.Abs(st.Percent-float64(p)) > 3 {
				diff("Percent %v, Win32_Battery %d", st.Percent, p)
			}
		}
	}
	if len(st.Batteries) == 0 && st.Percent != -1 {
		diff("Percent %v without a battery", st.Percent)
	}
	if w.ACPI != nil && len(*w.ACPI) > 0 {
		online := false
		for _, b := range *w.ACPI {
			online = online || b.Online
		}
		if st.OnBattery == online {
			diff("OnBattery %v, root\\wmi BatteryStatus PowerOnline %v", st.OnBattery, online)
		}
	}
	if n := w.Net; n != nil {
		if st.OnBattery != (n.Line == "Offline") {
			diff("OnBattery %v, PowerLineStatus %s", st.OnBattery, n.Line)
		}
		if len(st.Batteries) == 1 {
			b := st.Batteries[0]
			if math.Abs(b.Percent-100*n.Percent) > 2 {
				diff("Percent %v, BatteryLifePercent %v", b.Percent, n.Percent)
			}
			if (b.State == Charging) != strings.Contains(n.Charge, "Charging") {
				diff("State %v, BatteryChargeStatus %s", b.State, n.Charge)
			}
			left := time.Duration(n.Seconds) * time.Second
			if b.TimeToEmpty > 0 && left > 0 && (b.TimeToEmpty-left).Abs() > max(10*time.Minute, left/4) {
				diff("TimeToEmpty %v, BatteryLifeRemaining %v", b.TimeToEmpty, left)
			}
		}
	}
	if w.Saver != "" && st.PowerSaver != (w.Saver == "On") {
		diff("PowerSaver %v, EnergySaverStatus %s", st.PowerSaver, w.Saver)
	}
	return diffs
}

func TestLiveRead(t *testing.T) {
	liveGate(t)
	var diffs []string
	for try := range 3 {
		if try > 0 {
			time.Sleep(3 * time.Second)
		}
		st, err := Read(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("Read: %+v", st)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		out, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", powerScript).Output()
		cancel()
		if err != nil {
			t.Logf("skipped: PowerShell: %v", err)
			return
		}
		t.Logf("PowerShell: %s", out)
		var w winPower
		if err := json.Unmarshal(bytes.TrimPrefix(bytes.TrimSpace(out), []byte("\ufeff")), &w); err != nil {
			t.Logf("skipped: PowerShell's answer: %v", err)
			return
		}
		if diffs = w.compare(st); diffs == nil {
			break
		}
	}
	for _, d := range diffs {
		t.Error(d)
	}
}

const (
	esSystemRequired  = 0x1 // ES_SYSTEM_REQUIRED
	esDisplayRequired = 0x2 // ES_DISPLAY_REQUIRED
)

// executionState is what every process together asks of the system now
// (CallNtPowerInformation, SystemExecutionState): the one view of power
// requests that needs no administrator.
func executionState(t *testing.T) uint32 {
	t.Helper()
	const systemExecutionState = 16
	var state uint32
	r, _, _ := syscall.NewLazyDLL("powrprof.dll").NewProc("CallNtPowerInformation").Call(
		systemExecutionState, 0, 0, uintptr(unsafe.Pointer(&state)), unsafe.Sizeof(state))
	if uint32(r) != 0 {
		t.Fatalf("CallNtPowerInformation: %#x", uint32(r))
	}
	return state
}

// powercfgRequests is "powercfg /requests", which only an administrator
// may ask.
func powercfgRequests() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "powercfg.exe", "/requests").Output()
	return string(out), err
}

// await polls ok for five seconds.
func await(ok func() bool) bool {
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if ok() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

func TestLiveInhibit(t *testing.T) {
	liveGate(t)
	for _, c := range []struct {
		name string
		what Inhibition
		bits uint32
	}{
		{"idle", InhibitIdle, esSystemRequired | esDisplayRequired},
		{"sleep", InhibitSleep, esSystemRequired},
	} {
		t.Run(c.name, func(t *testing.T) {
			reason := fmt.Sprintf("radlib power live test %d %s", os.Getpid(), c.name)
			before := executionState(t)
			release, err := Inhibit(context.Background(), c.what, reason)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if !await(func() bool { return executionState(t)&c.bits == c.bits }) {
				t.Errorf("execution state %#x while holding, want the bits %#x", executionState(t), c.bits)
			}
			held := executionState(t)
			list, listErr := powercfgRequests()
			if listErr != nil {
				t.Logf("skipped: powercfg /requests (needs an administrator): %v", listErr)
			} else if !strings.Contains(list, reason) {
				t.Errorf("powercfg /requests does not list %q:\n%s", reason, list)
			} else {
				t.Logf("powercfg /requests:\n%s", list)
			}
			release()
			release() // a second call does nothing
			// Bits another program held before may stay.
			free := c.bits &^ before
			gone := await(func() bool { return executionState(t)&free == 0 })
			t.Logf("execution state: before %#x, held %#x, released %#x", before, held, executionState(t))
			if !gone {
				t.Errorf("bits %#x still set after release (or another program took them just now)", free)
			}
			if listErr == nil {
				if list, err := powercfgRequests(); err == nil && strings.Contains(list, reason) {
					t.Errorf("still listed after release:\n%s", list)
				}
			}
		})
	}
}

// Nothing may change during the test. Registering for a power setting
// makes Windows send its current value, so that shows the window and the
// registration work; suspend and resume registration can only be asked
// for.
func TestLiveWatch(t *testing.T) {
	liveGate(t)
	changed, stop := windowsChangeEvents(context.Background())
	defer stop()
	if changed == nil {
		t.Fatal("no window for power setting notifications")
	}
	select {
	case <-changed:
		t.Log("got the power settings' current values")
	case <-time.After(5 * time.Second):
		t.Error("no power setting notification after registering")
	}

	w, err := winshell.Start(0, func(uint32, uintptr, uintptr) (uintptr, bool) { return 0, false })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close(nil)
	err = w.Call(context.Background(), func() error {
		h, _, e := procRegisterSuspendResumeNotification.Call(uintptr(w.HWND()), deviceNotifyWindowHandle)
		if h == 0 {
			return fmt.Errorf("RegisterSuspendResumeNotification: %w", e)
		}
		procUnregisterSuspendResumeNotif.Call(h)
		return nil
	})
	if err != nil {
		t.Error(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	ch, err := Watch(ctx, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for ev := range ch {
		t.Logf("event: %+v", ev)
		if ev.Kind != Changed {
			t.Errorf("event of kind %d while the machine stayed awake", ev.Kind)
		}
	}
}
