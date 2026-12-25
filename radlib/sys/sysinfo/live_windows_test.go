//go:build windows

package sysinfo_test

// Live tests: the package against the CIM classes, the registry and
// Get-NetAdapterStatistics, read with PowerShell. With
// RADLIB_SYSINFO_LIVE=1 only.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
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

// livePS runs a PowerShell script that prints JSON and decodes it into
// v. A PowerShell that is missing or refuses is logged and reported as
// false. The script holds no double quotes.
func livePS(t *testing.T, script string, v any) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	script = "$ErrorActionPreference='Stop';$ProgressPreference='SilentlyContinue';" +
		"try{[Console]::OutputEncoding=[Text.Encoding]::UTF8}catch{};" + script
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Logf("not compared: PowerShell: %v: %s", err, stderr.String())
		return false
	}
	out = bytes.TrimPrefix(bytes.TrimSpace(out), []byte("\ufeff"))
	if err := json.Unmarshal(out, v); err != nil {
		t.Errorf("PowerShell's JSON: %v: %s", err, out)
		return false
	}
	return true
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

func liveSame(t *testing.T, what, got, want string) {
	t.Helper()
	t.Logf("%s: %q; system: %q", what, got, want)
	if got != want {
		t.Errorf("%s = %q, the system says %q", what, got, want)
	}
}

type liveSystem struct {
	OS struct {
		Caption, Version, BuildNumber              string
		TotalVisibleMemorySize, FreePhysicalMemory uint64 // KiB
		Uptime                                     int64  // seconds
	}
	Reg struct {
		ProductName, DisplayVersion string
		UBR                         uint64
	}
	Computer struct{ Manufacturer, Model string }
	CPU      []struct {
		Name                                     string
		NumberOfCores, NumberOfLogicalProcessors int
		Architecture                             int
	}
	PageFiles []struct{ AllocatedBaseSize, CurrentUsage uint64 } // MiB
}

func liveQuery(t *testing.T) (s liveSystem, ok bool) {
	t.Helper()
	ok = livePS(t, `$os = Get-CimInstance Win32_OperatingSystem;
$r = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion';
ConvertTo-Json -Compress -Depth 4 -InputObject @{
OS = @{Caption=$os.Caption; Version=$os.Version; BuildNumber=$os.BuildNumber; TotalVisibleMemorySize=$os.TotalVisibleMemorySize; FreePhysicalMemory=$os.FreePhysicalMemory; Uptime=[int64]((Get-Date) - $os.LastBootUpTime).TotalSeconds};
Reg = @{ProductName=$r.ProductName; DisplayVersion=$r.DisplayVersion; UBR=$r.UBR};
Computer = (Get-CimInstance Win32_ComputerSystem | Select-Object Manufacturer,Model);
CPU = @(Get-CimInstance Win32_Processor | Select-Object Name,NumberOfCores,NumberOfLogicalProcessors,Architecture);
PageFiles = @(Get-CimInstance Win32_PageFileUsage | Select-Object AllocatedBaseSize,CurrentUsage)}`, &s)
	return s, ok
}

func TestLiveSysinfoSystem(t *testing.T) {
	liveGate(t)
	ctx := context.Background()
	before, ok := liveQuery(t)
	h, err := sysinfo.ReadHost(ctx)
	if err != nil {
		t.Fatal(err)
	}
	m, err := sysinfo.ReadMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c, err := sysinfo.ReadCPU(ctx)
	if err != nil {
		t.Fatal(err)
	}
	up, err := sysinfo.ReadUptime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("ReadHost: %+v", h)
	t.Logf("ReadMemory: %+v", m)
	t.Logf("ReadCPU: %+v, uptime %v", c, up)
	if _, err := sysinfo.ReadLoad(ctx); !errors.Is(err, sysinfo.ErrUnsupported) {
		t.Errorf("ReadLoad: %v", err)
	}
	if _, err := sysinfo.ReadSensors(ctx); !errors.Is(err, sysinfo.ErrUnsupported) {
		t.Errorf("ReadSensors: %v", err)
	}
	if !ok {
		t.Skip("PowerShell not available")
	}
	after, ok := liveQuery(t)
	if !ok {
		after = before
	}
	t.Logf("system: %+v", before)

	// Caption is "Microsoft Windows 11 Pro", translated in some editions.
	for _, name := range []string{"Windows 10", "Windows 11", "Windows Server"} {
		if strings.Contains(before.OS.Caption, name) != strings.Contains(h.OSName, name) {
			t.Errorf("OSName %q, Win32_OperatingSystem says %q", h.OSName, before.OS.Caption)
		}
	}
	liveSame(t, "Kernel", h.Kernel, before.OS.Version)
	liveSame(t, "OSBuild", h.OSBuild, before.OS.BuildNumber+"."+strconv.FormatUint(before.Reg.UBR, 10))
	liveSame(t, "OSVersion", h.OSVersion, before.Reg.DisplayVersion)
	// The package leaves out what firmware left unfilled.
	for _, f := range []struct{ what, got, want string }{
		{"Vendor", h.Vendor, before.Computer.Manufacturer},
		{"Model", h.Model, before.Computer.Model},
	} {
		if f.got == "" {
			t.Logf("%s empty; Win32_ComputerSystem: %q", f.what, f.want)
			continue
		}
		liveSame(t, f.what, f.got, strings.TrimSpace(f.want))
	}

	if len(before.CPU) > 0 {
		cores, threads := 0, 0
		for _, p := range before.CPU {
			cores += p.NumberOfCores
			threads += p.NumberOfLogicalProcessors
		}
		liveSame(t, "CPU model", c.Model, strings.TrimSpace(before.CPU[0].Name))
		liveSame(t, "cores", strconv.Itoa(c.Cores), strconv.Itoa(cores))
		liveSame(t, "threads", strconv.Itoa(c.Threads), strconv.Itoa(threads))
		arch := map[int]string{0: "386", 5: "arm", 9: "amd64", 12: "arm64"}[before.CPU[0].Architecture]
		liveSame(t, "Arch", h.Arch, arch)
	}

	liveWithin(t, "Total", m.Total, before.OS.TotalVisibleMemorySize<<10, before.OS.TotalVisibleMemorySize<<10, 0)
	liveWithin(t, "Available", m.Available, before.OS.FreePhysicalMemory<<10, after.OS.FreePhysicalMemory<<10,
		max(uint64(1<<30), m.Total/10))
	if m.Used != m.Total-m.Available {
		t.Errorf("Used %d, Total %d, Available %d", m.Used, m.Total, m.Available)
	}
	used := func(s liveSystem) (size, use uint64) {
		for _, p := range s.PageFiles {
			size += p.AllocatedBaseSize << 20
			use += p.CurrentUsage << 20
		}
		return size, use
	}
	size0, use0 := used(before)
	size1, use1 := used(after)
	liveWithin(t, "SwapTotal", m.SwapTotal, size0, size1, 4<<20)
	if m.SwapFree > m.SwapTotal {
		t.Errorf("SwapFree %d over SwapTotal %d", m.SwapFree, m.SwapTotal)
	} else {
		liveWithin(t, "swap in use", m.SwapTotal-m.SwapFree, use0, use1, max(uint64(256<<20), size0/10))
	}

	d := up - time.Duration(before.OS.Uptime)*time.Second
	t.Logf("uptime %v; since LastBootUpTime %v", up, time.Duration(before.OS.Uptime)*time.Second)
	if d < -5*time.Minute || d > 5*time.Minute {
		t.Errorf("uptime %v, LastBootUpTime says %v", up, time.Duration(before.OS.Uptime)*time.Second)
	}
}

// liveProcessor is a row of the raw processor counters, in 100 ns.
type liveProcessor struct {
	Name                                                    string
	PercentIdleTime, PercentUserTime, PercentPrivilegedTime uint64
}

func TestLiveSysinfoCPUTimes(t *testing.T) {
	liveGate(t)
	ctx := context.Background()
	query := func() (map[string]liveProcessor, bool) {
		var rows []liveProcessor
		if !livePS(t, `ConvertTo-Json -Compress -InputObject @(Get-CimInstance Win32_PerfRawData_PerfOS_Processor | Select-Object Name,PercentIdleTime,PercentUserTime,PercentPrivilegedTime)`, &rows) {
			return nil, false
		}
		m := map[string]liveProcessor{}
		for _, r := range rows {
			m[r.Name] = r
		}
		return m, true
	}
	before, ok := query()
	total, per, err := sysinfo.ReadCPUTimes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Skip("the processor counters are not available")
	}
	after, ok := query()
	if !ok {
		return
	}
	var sum sysinfo.CPUTimes
	for _, p := range per {
		sum.User += p.User
		sum.System += p.System
		sum.Idle += p.Idle
		sum.IRQ += p.IRQ
	}
	t.Logf("total %+v; the processors' sum %+v", total, sum)
	// One processor group, at most 64 processors, is listed.
	if n := len(before) - 1; n <= 64 && len(per) != n {
		t.Errorf("%d processors, the counters have %d", len(per), n)
	}
	ticks := func(d time.Duration) uint64 { return uint64(d / 100) }
	const slack = uint64(5 * time.Second / 100)
	// Every processor has run as long as the others, so its times add up to
	// about the same.
	var least, most time.Duration
	for i, p := range per {
		all := p.User + p.System + p.IRQ + p.Idle
		if i == 0 || all < least {
			least = all
		}
		most = max(most, all)
	}
	if most-least > 5*time.Second {
		t.Errorf("the processors' times add up to %v to %v", least, most)
	}
	for i, p := range per {
		a, b := before[strconv.Itoa(i)], after[strconv.Itoa(i)]
		if a.Name == "" {
			continue
		}
		name := "processor " + a.Name
		// The counter measures idle time more finely than the clock ticks
		// that the other times are counted in, and drifts from them by up
		// to about a hundredth over days.
		liveWithin(t, name+" idle", ticks(p.Idle), a.PercentIdleTime, b.PercentIdleTime, slack+ticks(p.Idle)/50)
		liveWithin(t, name+" user", ticks(p.User), a.PercentUserTime, b.PercentUserTime, slack)
		t.Logf("%s system %d + interrupts %d; privileged %d", name, ticks(p.System), ticks(p.IRQ), a.PercentPrivilegedTime)
		liveWithin(t, name+" system and interrupts", ticks(p.System+p.IRQ), a.PercentPrivilegedTime, b.PercentPrivilegedTime,
			slack+ticks(p.System+p.IRQ)/10)
	}
}

func TestLiveSysinfoDiskIO(t *testing.T) {
	liveGate(t)
	type disk struct {
		Name                                                                         string
		DiskReadBytesPersec, DiskWriteBytesPersec, DiskReadsPersec, DiskWritesPersec uint64
	}
	query := func() (map[string]disk, bool) {
		var rows []disk
		if !livePS(t, `ConvertTo-Json -Compress -InputObject @(Get-CimInstance Win32_PerfRawData_PerfDisk_PhysicalDisk | Select-Object Name,DiskReadBytesPersec,DiskWriteBytesPersec,DiskReadsPersec,DiskWritesPersec)`, &rows) {
			return nil, false
		}
		// Instances are named "0 C:", "1 D: E:" and "_Total".
		m := map[string]disk{}
		for _, r := range rows {
			if n, _, _ := strings.Cut(r.Name, " "); n != "_Total" {
				m["PhysicalDrive"+n] = r
			}
		}
		return m, true
	}
	before, ok := query()
	got, err := sysinfo.ReadDiskIO(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range got {
		t.Logf("ReadDiskIO: %+v", d)
	}
	if !ok {
		t.Skip("the disk counters are not available")
	}
	after, ok := query()
	if !ok {
		return
	}
	mine := map[string]sysinfo.DiskIO{}
	for _, d := range got {
		mine[d.Name] = d
	}
	for name, a := range before {
		b, still := after[name]
		if !still {
			continue
		}
		d, has := mine[name]
		if !has {
			t.Errorf("the counters have %s, ReadDiskIO does not", name)
			continue
		}
		liveWithin(t, name+" bytes read", d.ReadBytes, a.DiskReadBytesPersec, b.DiskReadBytesPersec, 16<<20)
		liveWithin(t, name+" bytes written", d.WriteBytes, a.DiskWriteBytesPersec, b.DiskWriteBytesPersec, 16<<20)
		liveWithin(t, name+" reads", d.Reads, a.DiskReadsPersec, b.DiskReadsPersec, 1000)
		liveWithin(t, name+" writes", d.Writes, a.DiskWritesPersec, b.DiskWritesPersec, 1000)
	}
}

func TestLiveSysinfoNet(t *testing.T) {
	liveGate(t)
	type adapter struct {
		Name                                                                 string
		ReceivedBytes, SentBytes, ReceivedUnicastPackets, SentUnicastPackets uint64
	}
	query := func() (map[string]adapter, bool) {
		var rows []adapter
		if !livePS(t, `ConvertTo-Json -Compress -InputObject @(Get-NetAdapterStatistics | Select-Object Name,ReceivedBytes,SentBytes,ReceivedUnicastPackets,SentUnicastPackets)`, &rows) {
			return nil, false
		}
		m := map[string]adapter{}
		for _, r := range rows {
			m[r.Name] = r
		}
		return m, true
	}
	before, ok := query()
	got, err := sysinfo.ReadNetIO(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range got {
		t.Logf("ReadNetIO: %+v", n)
	}
	if !ok {
		t.Skip("Get-NetAdapterStatistics is not available")
	}
	after, ok := query()
	if !ok {
		return
	}
	mine := map[string]sysinfo.NetIO{}
	for _, n := range got {
		mine[n.Name] = n
	}
	for name, a := range before {
		b, still := after[name]
		if !still || a.ReceivedBytes+a.SentBytes == 0 {
			continue
		}
		n, has := mine[name]
		if !has {
			t.Errorf("Get-NetAdapterStatistics has %s, ReadNetIO does not", name)
			continue
		}
		slack := func(v uint64) uint64 { return 1<<20 + v/100 }
		liveWithin(t, name+" bytes received", n.RecvBytes, a.ReceivedBytes, b.ReceivedBytes, slack(n.RecvBytes))
		liveWithin(t, name+" bytes sent", n.SentBytes, a.SentBytes, b.SentBytes, slack(n.SentBytes))
		// RecvPackets counts multicast and broadcast packets too.
		t.Logf("%s packets %d received %d sent; unicast %d, %d", name, n.RecvPackets, n.SentPackets,
			a.ReceivedUnicastPackets, a.SentUnicastPackets)
		if n.RecvPackets+1000 < a.ReceivedUnicastPackets || n.SentPackets+1000 < a.SentUnicastPackets {
			t.Errorf("%s: fewer packets than the unicast ones alone", name)
		}
	}
}
