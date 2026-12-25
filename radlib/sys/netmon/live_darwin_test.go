package netmon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// The live tests compare the package with scutil, route and ifconfig on a
// real Mac:
//
//	RADLIB_NETMON_LIVE=1 go test ./radlib/sys/netmon -run TestLive -v
func liveGate(t *testing.T) {
	t.Helper()
	if os.Getenv("RADLIB_NETMON_LIVE") != "1" {
		t.Skip("set RADLIB_NETMON_LIVE=1")
	}
}

func liveTool(t *testing.T, name string, args ...string) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		t.Logf("skipped: %s %v: %v", name, args, err)
		return "", false
	}
	return string(out), true
}

var (
	nwiReach       = regexp.MustCompile(`REACH : flags 0x([0-9a-fA-F]+)`)
	routeInterface = regexp.MustCompile(`(?m)^\s*interface: (\S+)`)
)

// systemOnline is what the system says: scutil's reachability, or
// without it whether there is an IPv4 default route.
func systemOnline(t *testing.T) (online, known bool) {
	t.Helper()
	route4, ok4 := liveTool(t, "/sbin/route", "-n", "get", "default")
	if m := routeInterface.FindStringSubmatch(route4); m != nil {
		t.Logf("route: IPv4 default on %s", m[1])
	} else {
		t.Log("route: no IPv4 default route")
	}
	// A Mac has IPv6 default routes on its tunnels even offline, so this
	// one is only for the eye.
	if route6, ok := liveTool(t, "/sbin/route", "-n", "get", "-inet6", "default"); ok {
		if m := routeInterface.FindStringSubmatch(route6); m != nil {
			t.Logf("route: IPv6 default on %s", m[1])
		}
	}
	if nwi, ok := liveTool(t, "/usr/sbin/scutil", "--nwi"); ok {
		t.Logf("scutil --nwi:\n%s", nwi)
		if all := nwiReach.FindAllStringSubmatch(nwi, -1); all != nil {
			for _, m := range all {
				f, _ := strconv.ParseUint(m[1], 16, 32)
				// kSCNetworkReachabilityFlagsReachable and not
				// ...ConnectionRequired.
				online = online || f&(1<<1) != 0 && f&(1<<2) == 0
			}
			return online, true
		}
	}
	// route exits with an error when there is no route.
	return routeInterface.MatchString(route4), ok4
}

func TestLiveStatus(t *testing.T) {
	liveGate(t)
	if out, ok := liveTool(t, "/sbin/ifconfig", "-a"); ok {
		t.Logf("ifconfig -a:\n%s", out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var diff string
	for try := range 3 {
		if try > 0 {
			time.Sleep(3 * time.Second)
		}
		st, err := Check(ctx)
		if err != nil {
			t.Fatal(err)
		}
		online, known := systemOnline(t)
		t.Logf("Check: %+v; system online %v (known %v)", st, online, known)
		want := Status{Online: st.Online, Connectivity: None}
		if st.Online {
			want.Connectivity = Unknown
		}
		switch {
		case st != want:
			diff = fmt.Sprintf("Check %+v, want %+v", st, want)
		case known && st.Online != online:
			diff = fmt.Sprintf("Online %v, the system says %v", st.Online, online)
		default:
			diff = ""
		}
		if diff == "" {
			break
		}
	}
	if diff != "" {
		t.Error(diff)
	}
}

func TestLiveMonitor(t *testing.T) {
	liveGate(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	m, err := New(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, err := Check(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if m.Status() != st {
		t.Errorf("Monitor %+v, Check %+v", m.Status(), st)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	closed := time.After(5 * time.Second)
	for open := true; open; {
		select {
		case _, open = <-m.Changes():
		case <-closed:
			t.Fatal("Changes not closed")
		}
	}

	// Without the routing socket the monitor would only poll.
	fd, err := syscall.Socket(syscall.AF_ROUTE, syscall.SOCK_RAW, syscall.AF_UNSPEC)
	if err != nil {
		t.Fatalf("routing socket: %v", err)
	}
	syscall.Close(fd)
	events := make(chan struct{}, 1)
	stop, err := ifaceSource{}.watch(func() {
		select {
		case events <- struct{}{}:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	// Asking for a route is itself a routing message, which some
	// versions of macOS show every listener. No change may be made
	// here, so none arriving is only logged.
	liveTool(t, "/sbin/route", "-n", "get", "default")
	select {
	case <-events:
		t.Log("the routing socket delivered a message")
	case <-time.After(3 * time.Second):
		t.Log("no routing message in 3 s (not a failure: nothing changed)")
	}
}
