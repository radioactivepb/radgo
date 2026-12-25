package idle

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The live tests compare the package with ioreg on a real Mac. They need
// nobody to keep away from it:
//
//	RADLIB_IDLE_LIVE=1 go test ./radlib/sys/idle -run TestLive -v
func liveGate(t *testing.T) {
	t.Helper()
	if os.Getenv("RADLIB_IDLE_LIVE") != "1" {
		t.Skip("set RADLIB_IDLE_LIVE=1")
	}
}

func ioreg(t *testing.T, args ...string) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", args...).Output()
	if err != nil {
		t.Logf("skipped: ioreg %v: %v", args, err)
		return "", false
	}
	return string(out), true
}

var hidIdleTime = regexp.MustCompile(`"HIDIdleTime"\s*=\s*(\d+)`)

// systemIdle is IOHIDSystem's HIDIdleTime, in nanoseconds, as ioreg
// prints it.
func systemIdle(t *testing.T) (time.Duration, bool) {
	t.Helper()
	out, ok := ioreg(t, "-r", "-c", "IOHIDSystem", "-d", "1")
	if !ok {
		return 0, false
	}
	m := hidIdleTime.FindStringSubmatch(out)
	if m == nil {
		t.Log("skipped: ioreg shows no HIDIdleTime")
		return 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		t.Logf("skipped: HIDIdleTime %q: %v", m[1], err)
		return 0, false
	}
	return time.Duration(n), true
}

// systemLocked reads the lock flag of this user's console session from
// the registry's root.
func systemLocked(t *testing.T) (locked, ok bool) {
	t.Helper()
	out, ok := ioreg(t, "-n", "Root", "-d", "1")
	if !ok {
		return false, false
	}
	uid := regexp.MustCompile(`"kCGSSessionUserIDKey"=` + strconv.Itoa(os.Getuid()) + `\b`)
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, `"IOConsoleUsers"`) {
			continue
		}
		for _, session := range strings.Split(line, "}") {
			if uid.MatchString(session) {
				return strings.Contains(session, `"CGSSessionScreenIsLocked"=Yes`), true
			}
		}
	}
	t.Log("skipped: ioreg shows no console session of this user")
	return false, false
}

func TestLiveTime(t *testing.T) {
	liveGate(t)
	const slack = time.Second
	ctx := context.Background()
	compared, bad := 0, 0
	for range 10 {
		before, err := Time(ctx)
		if err != nil {
			t.Fatal(err)
		}
		sys, ok := systemIdle(t)
		if !ok {
			return
		}
		after, err := Time(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("Time %v, ioreg %v, Time %v", before, sys, after)
		if after < before {
			continue // input in between
		}
		compared++
		if sys >= before-slack && sys <= after+slack {
			return
		}
		bad++
		time.Sleep(700 * time.Millisecond)
	}
	if bad > 0 {
		t.Errorf("Time never agreed with HIDIdleTime (%d of %d readings)", bad, compared)
	} else {
		t.Log("skipped: there was input during every reading")
	}
}

func TestLiveLocked(t *testing.T) {
	liveGate(t)
	l, err := Locked(context.Background())
	if errors.Is(err, ErrUnsupported) {
		t.Skip("no window server session (run from a terminal on the desktop):", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	sys, ok := systemLocked(t)
	t.Logf("Locked %v, ioreg %v (known %v)", l, sys, ok)
	if ok && l != sys {
		t.Errorf("Locked %v, ioreg says %v", l, sys)
	}
}

// Someone may be using the machine, so an idle event is only required
// when the system says nobody has for long enough.
func TestLiveWatch(t *testing.T) {
	liveGate(t)
	const threshold = 2 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := Watch(ctx, threshold)
	if err != nil {
		t.Fatal(err)
	}
	var last Event
	got := 0
	take := func(ev Event) {
		t.Logf("event: %+v", ev)
		if ev.Idle != (ev.For >= threshold) {
			t.Errorf("Idle %v after %v with threshold %v", ev.Idle, ev.For, threshold)
		}
		last = ev
		got++
	}
	for end := time.After(10 * time.Second); ; {
		select {
		case ev := <-ch:
			take(ev)
			continue
		case <-end:
		}
		break
	}
	if got == 0 {
		t.Fatal("no event, not even the current state")
	}
	if sys, ok := systemIdle(t); ok {
		t.Logf("ioreg: idle for %v", sys)
		if sys > threshold+4*time.Second && !last.Idle {
			t.Errorf("idle for %v, but the last event is %+v", sys, last)
		}
	}
	if l, err := Locked(context.Background()); err == nil && l != last.Locked {
		t.Errorf("Locked %v, last event %+v", l, last)
	}
	cancel()
	for range ch {
	}
}
