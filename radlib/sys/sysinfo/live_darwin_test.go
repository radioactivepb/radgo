//go:build darwin && !ios

package sysinfo_test

// Live tests: the package against sw_vers, sysctl, vm_stat, top and
// netstat. With RADLIB_SYSINFO_LIVE=1 only.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/sysinfo"
)

func liveGate(t *testing.T) {
	t.Helper()
	if os.Getenv("RADLIB_SYSINFO_LIVE") != "1" {
		t.Skip("set RADLIB_SYSINFO_LIVE=1 to compare with the system's tools")
	}
}

// liveRun runs a system tool in the C locale. A tool that is missing or
// refuses is logged and reported as false.
func liveRun(t *testing.T, name string, args ...string) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Logf("not compared: %s %q: %v: %s", name, args, err, stderr.String())
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

func liveSysctl(t *testing.T, name string) (string, bool) {
	t.Helper()
	return liveRun(t, "/usr/sbin/sysctl", "-n", name)
}

// liveSame compares a value with what a tool printed.
func liveSame(t *testing.T, what, got, tool, want string, ok bool) {
	t.Helper()
	if !ok {
		return
	}
	t.Logf("%s: %q; %s: %q", what, got, tool, want)
	if got != want {
		t.Errorf("%s = %q, %s says %q", what, got, tool, want)
	}
}

// liveWithin checks a moving figure against the readings before and
// after it.
func liveWithin(t *testing.T, what string, got, before, after, slack uint64) {
	t.Helper()
	lo, hi := min(before, after), max(before, after)
	t.Logf("%s: %d; system: %d then %d", what, got, before, after)
	if got+slack < lo || got > hi+slack {
		t.Errorf("%s = %d, the system says %d to %d", what, got, lo, hi)
	}
}

func TestLiveSysinfoHost(t *testing.T) {
	liveGate(t)
	ctx := context.Background()
	h, err := sysinfo.ReadHost(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("ReadHost: %+v", h)
	v, ok := liveRun(t, "/usr/bin/sw_vers", "-productName")
	liveSame(t, "OSName", h.OSName, "sw_vers", v, ok)
	v, ok = liveRun(t, "/usr/bin/sw_vers", "-productVersion")
	liveSame(t, "OSVersion", h.OSVersion, "sw_vers", v, ok)
	v, ok = liveRun(t, "/usr/bin/sw_vers", "-buildVersion")
	liveSame(t, "OSBuild", h.OSBuild, "sw_vers", v, ok)
	v, ok = liveRun(t, "/usr/bin/uname", "-r")
	liveSame(t, "Kernel", h.Kernel, "uname", v, ok)
	v, ok = liveSysctl(t, "hw.model")
	liveSame(t, "Model", h.Model, "sysctl", v, ok)
	// Absent, and so not compared, on an Intel Mac older than Apple's own
	// processors.
	if v, ok = liveSysctl(t, "hw.optional.arm64"); ok {
		want := "amd64"
		if v == "1" {
			want = "arm64"
		}
		liveSame(t, "Arch", h.Arch, "hw.optional.arm64", want, true)
	}
	v, ok = liveSysctl(t, "machdep.cpu.brand_string")
	c, err := sysinfo.ReadCPU(ctx)
	if err != nil {
		t.Fatal(err)
	}
	liveSame(t, "CPU model", c.Model, "sysctl", v, ok)
	v, ok = liveSysctl(t, "hw.physicalcpu")
	liveSame(t, "cores", strconv.Itoa(c.Cores), "sysctl", v, ok)
	v, ok = liveSysctl(t, "hw.logicalcpu")
	liveSame(t, "threads", strconv.Itoa(c.Threads), "sysctl", v, ok)

	up, err := sysinfo.ReadUptime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok = liveSysctl(t, "kern.boottime"); ok {
		if m := regexp.MustCompile(`sec = (\d+)`).FindStringSubmatch(v); m != nil {
			sec, _ := strconv.ParseInt(m[1], 10, 64)
			want := time.Since(time.Unix(sec, 0))
			t.Logf("uptime %v; from kern.boottime %v", up, want)
			if d := up - want; d < -5*time.Second || d > 5*time.Second {
				t.Errorf("uptime %v, want %v", up, want)
			}
		}
	}

	if _, err := sysinfo.ReadDiskIO(ctx); !errors.Is(err, sysinfo.ErrUnsupported) {
		t.Errorf("ReadDiskIO: %v", err)
	}
	if _, err := sysinfo.ReadSensors(ctx); !errors.Is(err, sysinfo.ErrUnsupported) {
		t.Errorf("ReadSensors: %v", err)
	}
}

// liveVMStat returns vm_stat's page counts, in bytes, by name.
func liveVMStat(t *testing.T) (map[string]uint64, bool) {
	t.Helper()
	out, ok := liveRun(t, "/usr/bin/vm_stat")
	if !ok {
		return nil, false
	}
	m := regexp.MustCompile(`page size of (\d+) bytes`).FindStringSubmatch(out)
	if m == nil {
		t.Errorf("vm_stat without a page size: %q", out)
		return nil, false
	}
	page, _ := strconv.ParseUint(m[1], 10, 64)
	v := map[string]uint64{}
	for line := range strings.SplitSeq(out, "\n") {
		if k, n, ok := strings.Cut(line, ":"); ok {
			if pages, err := strconv.ParseUint(strings.Trim(n, " ."), 10, 64); err == nil {
				v[k] = pages * page
			}
		}
	}
	return v, true
}

func TestLiveSysinfoMemory(t *testing.T) {
	liveGate(t)
	before, ok := liveVMStat(t)
	m, err := sysinfo.ReadMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	after, ok2 := liveVMStat(t)
	t.Logf("ReadMemory: %+v", m)
	if v, ok := liveSysctl(t, "hw.memsize"); ok {
		liveSame(t, "Total", strconv.FormatUint(m.Total, 10), "sysctl", v, true)
	}
	if m.Used != m.Total-m.Available {
		t.Errorf("Used %d, Total %d, Available %d", m.Used, m.Total, m.Available)
	}
	slack := max(uint64(512<<20), m.Total/20)
	if ok && ok2 {
		t.Logf("vm_stat: %v", before)
		avail := func(v map[string]uint64) uint64 {
			return v["Pages free"] + v["Pages speculative"] + v["Pages inactive"] + v["Pages purgeable"]
		}
		liveWithin(t, "Free", m.Free, before["Pages free"], after["Pages free"], slack)
		liveWithin(t, "Available", m.Available, avail(before), avail(after), slack)
	}
	if v, ok := liveSysctl(t, "vm.swapusage"); ok {
		t.Logf("vm.swapusage: %s", v)
		mib := func(name string) uint64 {
			f := regexp.MustCompile(name + ` = ([0-9.]+)M`).FindStringSubmatch(v)
			if f == nil {
				t.Errorf("vm.swapusage without %s: %q", name, v)
				return 0
			}
			n, _ := strconv.ParseFloat(f[1], 64)
			return uint64(n * (1 << 20))
		}
		liveWithin(t, "SwapTotal", m.SwapTotal, mib("total"), mib("total"), 1<<20)
		liveWithin(t, "SwapFree", m.SwapFree, mib("free"), mib("free"), 256<<20)
	}
}

// liveTopCPU returns the user, system and idle percentages of the last
// sample top(1) takes over seconds.
func liveTopCPU(t *testing.T, seconds int) (user, sys, idle float64, ok bool) {
	t.Helper()
	out, ok := liveRun(t, "/usr/bin/top", "-l", "2", "-n", "0", "-s", strconv.Itoa(seconds))
	if !ok {
		return 0, 0, 0, false
	}
	all := regexp.MustCompile(`CPU usage: ([0-9.]+)% user, ([0-9.]+)% sys, ([0-9.]+)% idle`).FindAllStringSubmatch(out, -1)
	if len(all) == 0 {
		t.Logf("not compared: top printed no CPU usage")
		return 0, 0, 0, false
	}
	last := all[len(all)-1]
	f := func(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }
	return f(last[1]), f(last[2]), f(last[3]), true
}

func TestLiveSysinfoCPUTimes(t *testing.T) {
	liveGate(t)
	ctx := context.Background()
	// Keep half the processors busy, so that user and idle time are
	// both large and telling them apart means something.
	var stop atomic.Bool
	defer stop.Store(true)
	for range max(1, runtime.NumCPU()/2) {
		go func() {
			for !stop.Load() {
			}
		}()
	}
	time.Sleep(time.Second)

	var first, second sysinfo.CPUTimes
	var p0, p1 []sysinfo.CPUTimes
	var err0, err1 error
	done := make(chan struct{})
	go func() {
		defer close(done)
		// top's second sample starts about a second after it does.
		time.Sleep(time.Second)
		first, p0, err0 = sysinfo.ReadCPUTimes(ctx)
		time.Sleep(4 * time.Second)
		second, p1, err1 = sysinfo.ReadCPUTimes(ctx)
	}()
	user, sys, idle, ok := liveTopCPU(t, 4)
	<-done
	if err0 != nil || err1 != nil {
		t.Fatal(err0, err1)
	}
	t.Logf("ReadCPUTimes: %+v then %+v", first, second)

	n, has := liveSysctl(t, "hw.logicalcpu")
	if has {
		liveSame(t, "processors", strconv.Itoa(len(p1)), "sysctl", n, true)
	}
	if len(p0) != len(p1) || len(p1) == 0 {
		t.Fatalf("%d then %d processors", len(p0), len(p1))
	}
	var sum sysinfo.CPUTimes
	for _, p := range p1 {
		sum.User += p.User
		sum.Nice += p.Nice
		sum.System += p.System
		sum.Idle += p.Idle
	}
	if sum != second {
		t.Errorf("total %+v, the processors' sum %+v", second, sum)
	}

	d := second.Total() - first.Total()
	want := 4 * time.Second * time.Duration(len(p1))
	if d < want*8/10 || d > want*13/10 {
		t.Errorf("%v of processor time in 4 s on %d processors", d, len(p1))
	}
	if !ok || d <= 0 {
		return
	}
	share := func(a, b time.Duration) float64 { return 100 * float64(b-a) / float64(d) }
	gotUser := share(first.User+first.Nice, second.User+second.Nice)
	gotSys := share(first.System, second.System)
	gotIdle := share(first.Idle, second.Idle)
	t.Logf("user %.1f%% system %.1f%% idle %.1f%%; top: %.1f%% %.1f%% %.1f%%", gotUser, gotSys, gotIdle, user, sys, idle)
	for _, c := range []struct {
		name      string
		got, want float64
	}{{"user", gotUser, user}, {"system", gotSys, sys}, {"idle", gotIdle, idle}} {
		if d := c.got - c.want; d < -25 || d > 25 {
			t.Errorf("%s %.1f%%, top says %.1f%%", c.name, c.got, c.want)
		}
	}
}

func TestLiveSysinfoLoad(t *testing.T) {
	liveGate(t)
	l, err := sysinfo.ReadLoad(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	v, ok := liveSysctl(t, "vm.loadavg")
	if !ok {
		return
	}
	t.Logf("ReadLoad: %+v; vm.loadavg: %s", l, v)
	f := strings.Fields(strings.Trim(v, "{} "))
	if len(f) != 3 {
		t.Fatalf("vm.loadavg %q", v)
	}
	for i, got := range []float64{l.One, l.Five, l.Fifteen} {
		want, err := strconv.ParseFloat(f[i], 64)
		if err != nil {
			t.Fatal(err)
		}
		if d := got - want; d < -0.5-want/5 || d > 0.5+want/5 {
			t.Errorf("load %d = %.2f, sysctl says %.2f", i, got, want)
		}
	}
}

// liveNetstat returns netstat's counters of each interface, from its
// link-level rows.
func liveNetstat(t *testing.T) (map[string]sysinfo.NetIO, bool) {
	t.Helper()
	out, ok := liveRun(t, "/usr/sbin/netstat", "-ibn")
	if !ok {
		return nil, false
	}
	m := map[string]sysinfo.NetIO{}
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(line)
		// Name Mtu <Link#n> [address] Ipkts Ierrs Ibytes Opkts Oerrs Obytes Coll
		if len(f) < 10 || !strings.HasPrefix(f[2], "<Link#") {
			continue
		}
		var v [7]uint64
		bad := false
		for i, s := range f[len(f)-7:] {
			n, err := strconv.ParseUint(s, 10, 64)
			v[i], bad = n, bad || err != nil
		}
		if bad {
			continue
		}
		name := strings.TrimSuffix(f[0], "*")
		m[name] = sysinfo.NetIO{Name: name, RecvPackets: v[0], RecvErrors: v[1], RecvBytes: v[2],
			SentPackets: v[3], SentErrors: v[4], SentBytes: v[5]}
	}
	return m, len(m) > 0
}

func TestLiveSysinfoNet(t *testing.T) {
	liveGate(t)
	before, ok := liveNetstat(t)
	got, err := sysinfo.ReadNetIO(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	after, ok2 := liveNetstat(t)
	if !ok || !ok2 {
		t.Skip("netstat's table not available")
	}
	mine := map[string]sysinfo.NetIO{}
	for _, n := range got {
		mine[n.Name] = n
	}
	for name, a := range before {
		b, still := after[name]
		if !still {
			continue
		}
		n, has := mine[name]
		if !has {
			t.Errorf("netstat has %s, ReadNetIO does not", name)
			continue
		}
		t.Logf("%s: ReadNetIO %+v", name, n)
		// The byte counts are whole: not cut to 32 bits, not rounded.
		liveWithin(t, name+" bytes received", n.RecvBytes, a.RecvBytes, b.RecvBytes, 64)
		liveWithin(t, name+" bytes sent", n.SentBytes, a.SentBytes, b.SentBytes, 64)
		liveWithin(t, name+" packets received", n.RecvPackets, a.RecvPackets, b.RecvPackets, 4)
		liveWithin(t, name+" packets sent", n.SentPackets, a.SentPackets, b.SentPackets, 4)
		liveWithin(t, name+" receive errors", n.RecvErrors, a.RecvErrors, b.RecvErrors, 4)
		liveWithin(t, name+" send errors", n.SentErrors, a.SentErrors, b.SentErrors, 4)
	}
}
