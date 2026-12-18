package sysinfo_test

import (
	"context"
	"fmt"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/sysinfo"
)

// An About dialog or crash report header.
func ExampleReadHost() {
	ctx := context.Background()
	h, err := sysinfo.ReadHost(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	m, _ := sysinfo.ReadMemory(ctx)
	c, _ := sysinfo.ReadCPU(ctx)
	fmt.Printf("%s (kernel %s, %s)\n", h.PrettyName, h.Kernel, h.Arch)
	fmt.Printf("%s, %d cores / %d threads, %.1f GiB\n", c.Model, c.Cores, c.Threads, float64(m.Total)/(1<<30))
}

// A monitor keeps the last reading and computes usage on each tick
// instead of blocking in MeasureCPU.
func ExampleCPUTimes_UsageSince() {
	ctx := context.Background()
	prev, _, err := sysinfo.ReadCPUTimes(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for range 3 {
		<-tick.C
		cur, _, err := sysinfo.ReadCPUTimes(ctx)
		if err != nil {
			return
		}
		fmt.Printf("CPU %.0f%%\n", cur.UsageSince(prev))
		prev = cur
	}
}

// Network speed: the difference between two readings over the time
// between them.
func ExampleReadNetIO() {
	ctx := context.Background()
	before, err := sysinfo.ReadNetIO(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	time.Sleep(time.Second)
	after, _ := sysinfo.ReadNetIO(ctx)
	prev := map[string]sysinfo.NetIO{}
	for _, n := range before {
		prev[n.Name] = n
	}
	for _, n := range after {
		if p, ok := prev[n.Name]; ok {
			fmt.Printf("%s: %d B/s down, %d B/s up\n", n.Name, n.RecvBytes-p.RecvBytes, n.SentBytes-p.SentBytes)
		}
	}
}

func ExampleCPUTimes_UsageSince_fixed() {
	a := sysinfo.CPUTimes{User: 4 * time.Second, Idle: 6 * time.Second}
	b := sysinfo.CPUTimes{User: 7 * time.Second, Idle: 7 * time.Second}
	fmt.Printf("%.0f%%\n", b.UsageSince(a))
	// Output: 75%
}
