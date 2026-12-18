//go:build linux

package sysinfo

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"
)

// The live tests read this machine's /proc and /sys, which only checks
// that the real files parse into plausible numbers.

func TestSysinfoLiveLinux(t *testing.T) {
	ctx := context.Background()
	h, err := ReadHost(ctx)
	if err != nil || h.Kernel == "" || h.Arch == "" || h.OSID == "" {
		t.Fatalf("host %+v %v", h, err)
	}
	if runtime.GOARCH == "amd64" && h.Arch != "amd64" {
		t.Errorf("arch %q", h.Arch)
	}
	m, err := ReadMemory(ctx)
	if err != nil || m.Total == 0 || m.Available > m.Total {
		t.Fatalf("memory %+v %v", m, err)
	}
	c, err := ReadCPU(ctx)
	if err != nil || c.Threads < 1 || c.Cores < 1 || c.Cores > c.Threads {
		t.Fatalf("cpu %+v %v", c, err)
	}
	total, per, err := ReadCPUTimes(ctx)
	if err != nil || total.Total() <= 0 || len(per) < 1 {
		t.Fatalf("times %+v %d %v", total, len(per), err)
	}
	if _, err := ReadLoad(ctx); err != nil {
		t.Fatal(err)
	}
	if up, err := ReadUptime(ctx); err != nil || up <= 0 {
		t.Fatalf("uptime %v %v", up, err)
	}
	n, err := ReadNetIO(ctx)
	if err != nil || len(n) == 0 {
		t.Fatalf("net %v %v", n, err)
	}
	if _, err := ReadSensors(ctx); err != nil {
		t.Fatal(err)
	}
	u, err := MeasureCPU(ctx, 50*time.Millisecond)
	if err != nil || u.Total < 0 || u.Total > 100 {
		t.Fatalf("usage %+v %v", u, err)
	}
}

func TestSysinfoLiveLinuxDiskIO(t *testing.T) {
	if _, err := os.Stat("/sys/block"); err != nil {
		t.Skip("no /sys/block (a container without sysfs):", err)
	}
	if _, err := ReadDiskIO(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestSysinfoMeasureCPUCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := MeasureCPU(ctx, time.Hour); err == nil {
		t.Fatal("want context error")
	}
}
