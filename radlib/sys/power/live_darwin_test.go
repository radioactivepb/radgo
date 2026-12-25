package power

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The live tests compare the package with pmset on a real Mac:
//
//	RADLIB_POWER_LIVE=1 go test ./radlib/sys/power -run TestLive -v
func liveGate(t *testing.T) {
	t.Helper()
	if os.Getenv("RADLIB_POWER_LIVE") != "1" {
		t.Skip("set RADLIB_POWER_LIVE=1")
	}
}

func pmset(t *testing.T, what ...string) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/pmset", append([]string{"-g"}, what...)...).Output()
	if err != nil {
		t.Logf("skipped: pmset -g %v: %v", what, err)
		return "", false
	}
	return string(out), true
}

type pmsetBattery struct {
	name    string
	percent float64
	state   string
	left    time.Duration // 0 without an estimate
}

var (
	pmsetSource  = regexp.MustCompile(`Now drawing from '([^']*)'`)
	pmsetLine    = regexp.MustCompile(`(?m)^\s*-(InternalBattery\S*)[^\t\n]*\t(\d+)%;\s*([^;\n]+);?([^\n]*)$`)
	pmsetLeft    = regexp.MustCompile(`(\d+):(\d+) remaining`)
	pmsetLowMode = regexp.MustCompile(`(?m)^\s*(lowpowermode|powermode)\s+(\d+)`)
)

func stateMatches(pm string, s State) bool {
	switch strings.TrimSpace(pm) {
	case "charging":
		return s == Charging
	case "discharging":
		return s == Discharging
	case "charged":
		return s == Full
	case "finishing charge":
		return s == Charging || s == Full
	case "AC attached":
		return s == NotCharging
	}
	return false
}

// compareBatt returns what differs between st and pmset -g batt.
func compareBatt(st Status, out string) (diffs []string) {
	diff := func(f string, a ...any) { diffs = append(diffs, fmt.Sprintf(f, a...)) }
	src := pmsetSource.FindStringSubmatch(out)
	if src == nil {
		return []string{"pmset named no power source"}
	}
	if onBattery := src[1] == "Battery Power"; onBattery != st.OnBattery {
		diff("OnBattery %v, pmset draws from %q", st.OnBattery, src[1])
	}
	var bats []pmsetBattery
	for _, m := range pmsetLine.FindAllStringSubmatch(out, -1) {
		p, _ := strconv.ParseFloat(m[2], 64)
		b := pmsetBattery{name: m[1], percent: p, state: m[3]}
		if l := pmsetLeft.FindStringSubmatch(m[4]); l != nil {
			h, _ := strconv.Atoi(l[1])
			mins, _ := strconv.Atoi(l[2])
			b.left = time.Duration(h)*time.Hour + time.Duration(mins)*time.Minute
		}
		bats = append(bats, b)
	}
	if len(bats) != len(st.Batteries) {
		diff("%d batteries, pmset lists %d", len(st.Batteries), len(bats))
		return diffs
	}
	if len(bats) == 0 && st.Percent != -1 {
		diff("Percent %v without a battery", st.Percent)
	}
	for _, p := range bats {
		found := false
		for _, b := range st.Batteries {
			if b.Name != p.name {
				continue
			}
			found = true
			if math.Abs(b.Percent-p.percent) > 2 {
				diff("%s: %v%%, pmset %v%%", b.Name, b.Percent, p.percent)
			}
			if !stateMatches(p.state, b.State) {
				diff("%s: state %v, pmset %q", b.Name, b.State, p.state)
			}
			got := b.TimeToEmpty
			if b.State == Charging {
				got = b.TimeToFull
			}
			if got > 0 && p.left > 0 && (got-p.left).Abs() > max(10*time.Minute, p.left/5) {
				diff("%s: time left %v, pmset %v", b.Name, got, p.left)
			}
		}
		if !found {
			diff("pmset's battery %s is not in Read", p.name)
		}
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
		out, ok := pmset(t, "batt")
		if !ok {
			return
		}
		t.Logf("pmset -g batt:\n%s", out)
		if diffs = compareBatt(st, out); diffs == nil {
			break
		}
	}
	for _, d := range diffs {
		t.Error(d)
	}
}

func TestLivePowerSaver(t *testing.T) {
	liveGate(t)
	st, err := Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out, ok := pmset(t)
	if !ok {
		return
	}
	m := pmsetLowMode.FindStringSubmatch(out)
	if m == nil {
		t.Logf("skipped: pmset -g names no low power mode:\n%s", out)
		return
	}
	t.Logf("PowerSaver %v, pmset %s %s", st.PowerSaver, m[1], m[2])
	// powermode: 0 automatic, 1 low power, 2 high power.
	if st.PowerSaver != (m[2] == "1") {
		t.Errorf("PowerSaver %v, pmset %s is %s", st.PowerSaver, m[1], m[2])
	}
}

// assertion returns pmset's line for the assertion with this reason, or
// "", waiting until it is there or gone as present says.
func assertion(t *testing.T, reason string, present bool) (line string, ok bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		out, ok := pmset(t, "assertions")
		if !ok {
			return "", false
		}
		line = ""
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, reason) {
				line = strings.TrimSpace(l)
			}
		}
		if (line != "") == present || time.Now().After(end) {
			return line, true
		}
	}
}

func TestLiveInhibit(t *testing.T) {
	liveGate(t)
	for _, c := range []struct {
		what Inhibition
		typ  string
	}{
		{InhibitIdle, "PreventUserIdleDisplaySleep"},
		{InhibitSleep, "PreventUserIdleSystemSleep"},
	} {
		t.Run(c.typ, func(t *testing.T) {
			reason := fmt.Sprintf("radlib power live test %d-%d", os.Getpid(), c.what)
			release, err := Inhibit(context.Background(), c.what, reason)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			line, ok := assertion(t, reason, true)
			if !ok {
				return
			}
			t.Logf("held: %s", line)
			if !strings.Contains(line, c.typ) || !strings.Contains(line, fmt.Sprintf("pid %d(", os.Getpid())) {
				t.Errorf("want a %s assertion of this process, pmset has %q", c.typ, line)
			}
			release()
			release() // a second call does nothing
			if line, ok := assertion(t, reason, false); ok && line != "" {
				t.Errorf("still held after release: %s", line)
			}
		})
	}
}

// Nothing may change during the test, so this only checks that Watch
// runs, reports no sleep that did not happen and closes its channel.
func TestLiveWatch(t *testing.T) {
	liveGate(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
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
