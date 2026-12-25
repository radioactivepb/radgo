//go:build darwin

package sysinfo

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// Mach and routing constants from <mach/host_info.h>,
// <mach/processor_info.h> and <net/route.h>.
const (
	hostVMInfo64         = 4
	hostVMInfo64Count    = 38 // sizeof(vm_statistics64) / sizeof(natural_t)
	processorCPULoadInfo = 2
	cpuStateMax          = 4 // user, system, idle, nice
	netRtIfList2         = 6
	ctlNet               = 4  // CTL_NET
	pfLink               = 18 // PF_LINK
	netlinkGeneric       = 0
	ifmibIfData          = 2
	ifDataGeneral        = 1
	darwinTick           = 10 * time.Millisecond // CLK_TCK is 100
	kernSuccess          = 0
)

type machFuncs struct {
	hostSelf, hostStatistics64, hostProcessorInfo, hostPageSize uintptr
	vmDeallocate, memcpy, sysctl                                uintptr
	taskSelf                                                    uint32
	host                                                        uintptr
}

var mach = sync.OnceValues(func() (*machFuncs, error) {
	l, err := ffi.Open("/usr/lib/libSystem.B.dylib", ffi.RTLD_LAZY)
	if err != nil {
		return nil, fmt.Errorf("sysinfo: %w", err)
	}
	f := &machFuncs{}
	var taskSelfVar uintptr
	for _, s := range []struct {
		p    *uintptr
		name string
	}{
		{&f.hostSelf, "mach_host_self"},
		{&f.hostStatistics64, "host_statistics64"},
		{&f.hostProcessorInfo, "host_processor_info"},
		{&f.hostPageSize, "host_page_size"},
		{&f.sysctl, "sysctl"},
		{&f.vmDeallocate, "vm_deallocate"},
		{&f.memcpy, "memcpy"},
		{&taskSelfVar, "mach_task_self_"},
	} {
		if *s.p, err = l.Sym(s.name); err != nil {
			return nil, fmt.Errorf("sysinfo: %w", err)
		}
	}
	// mach_task_self() is a macro reading the variable mach_task_self_.
	ffi.Call(f.memcpy, uintptr(unsafe.Pointer(&f.taskSelf)), taskSelfVar, 4)
	// Each mach_host_self call adds a reference to the port: take one.
	f.host = uintptr(uint32(ffi.Call(f.hostSelf)))
	return f, nil
})

// sysctlBytes returns a sysctl's value padded with zeros to size bytes
// (syscall.Sysctl drops a trailing zero byte).
func sysctlBytes(name string, size int) ([]byte, error) {
	s, err := syscall.Sysctl(name)
	if err != nil {
		return nil, err
	}
	b := []byte(s)
	if len(b) < size {
		b = append(b, make([]byte, size-len(b))...)
	}
	return b, nil
}

// sysctlUint reads a 32- or 64-bit integer sysctl.
func sysctlUint(name string) (uint64, error) {
	b, err := sysctlBytes(name, 8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b), nil
}

func sysctlString(name string) string {
	s, err := syscall.Sysctl(name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(s, "\x00"))
}

func readHost(ctx context.Context) (Host, error) {
	h := Host{OSName: "macOS", OSID: "macos", Vendor: "Apple"}
	h.OSVersion = sysctlString("kern.osproductversion")
	h.OSBuild = sysctlString("kern.osversion")
	h.Kernel = sysctlString("kern.osrelease")
	h.Model = sysctlString("hw.model")
	h.Arch = archName(sysctlString("hw.machine"))
	if v, err := sysctlUint("sysctl.proc_translated"); err == nil && v&0xffffffff == 1 {
		h.Arch = "arm64" // an amd64 program under Rosetta
	}
	h.PrettyName = strings.TrimSpace(h.OSName + " " + h.OSVersion)
	if h.Kernel == "" {
		return h, fmt.Errorf("sysinfo: sysctl kern.osrelease failed")
	}
	return h, nil
}

func readMemory(ctx context.Context) (Memory, error) {
	total, err := sysctlUint("hw.memsize")
	if err != nil {
		return Memory{}, fmt.Errorf("sysinfo: hw.memsize: %w", err)
	}
	m := Memory{Total: total}
	if b, err := sysctlBytes("vm.swapusage", 32); err == nil { // struct xsw_usage
		m.SwapTotal = binary.LittleEndian.Uint64(b[0:])
		m.SwapFree = min(binary.LittleEndian.Uint64(b[8:]), m.SwapTotal)
	}
	f, err := mach()
	if err != nil {
		return m, err
	}
	// The counts are in the kernel's pages. hw.pagesize is the program's
	// page size, 4 KiB under Rosetta where the kernel's is 16.
	var page uintptr
	if kr := int32(ffi.Call(f.hostPageSize, f.host, uintptr(unsafe.Pointer(&page)))); kr != kernSuccess || page == 0 {
		return m, fmt.Errorf("sysinfo: host_page_size: %d", kr)
	}
	var vm [hostVMInfo64Count]uint32
	count := uint32(hostVMInfo64Count)
	if kr := int32(ffi.Call(f.hostStatistics64, f.host, hostVMInfo64, uintptr(unsafe.Pointer(&vm[0])), uintptr(unsafe.Pointer(&count)))); kr != kernSuccess {
		return m, fmt.Errorf("sysinfo: host_statistics64: %d", kr)
	}
	// vm_statistics64: free_count, active_count, inactive_count,
	// wire_count, ..., purgeable_count at word 22, speculative_count 23.
	free, inactive, purgeable, speculative := uint64(vm[0]), uint64(vm[2]), uint64(vm[22]), uint64(vm[23])
	m.Free = min((free-min(free, speculative))*uint64(page), total)
	m.Available = min((free+inactive+purgeable)*uint64(page), total)
	m.Used = total - m.Available
	return m, nil
}

func readCPU(ctx context.Context) (CPU, error) {
	c := CPU{Model: sysctlString("machdep.cpu.brand_string")}
	if n, err := sysctlUint("hw.physicalcpu"); err == nil {
		c.Cores = int(n & 0xffffffff)
	}
	n, err := sysctlUint("hw.logicalcpu")
	if err != nil {
		return c, fmt.Errorf("sysinfo: hw.logicalcpu: %w", err)
	}
	c.Threads = int(n & 0xffffffff)
	if c.Cores == 0 {
		c.Cores = c.Threads
	}
	return c, nil
}

func readCPUTimes(ctx context.Context) (CPUTimes, []CPUTimes, error) {
	f, err := mach()
	if err != nil {
		return CPUTimes{}, nil, err
	}
	var ncpu, cnt uint32
	var info uintptr
	if kr := int32(ffi.Call(f.hostProcessorInfo, f.host, processorCPULoadInfo,
		uintptr(unsafe.Pointer(&ncpu)), uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&cnt)))); kr != kernSuccess {
		return CPUTimes{}, nil, fmt.Errorf("sysinfo: host_processor_info: %d", kr)
	}
	defer ffi.Call(f.vmDeallocate, uintptr(f.taskSelf), info, uintptr(cnt)*4)
	n := min(int(ncpu), int(cnt)/cpuStateMax, maxEntries)
	ticks := make([]uint32, n*cpuStateMax)
	if n > 0 {
		ffi.Call(f.memcpy, uintptr(unsafe.Pointer(&ticks[0])), info, uintptr(len(ticks))*4)
	}
	var total CPUTimes
	per := make([]CPUTimes, n)
	d := func(v uint32) time.Duration { return time.Duration(v) * darwinTick }
	for i := range per {
		t := ticks[i*cpuStateMax:]
		per[i] = CPUTimes{User: d(t[0]), System: d(t[1]), Idle: d(t[2]), Nice: d(t[3])}
		total.User += per[i].User
		total.System += per[i].System
		total.Idle += per[i].Idle
		total.Nice += per[i].Nice
	}
	return total, per, nil
}

func readLoad(ctx context.Context) (Load, error) {
	// struct loadavg { fixpt_t ldavg[3]; long fscale; }
	b, err := sysctlBytes("vm.loadavg", 24)
	if err != nil {
		return Load{}, fmt.Errorf("sysinfo: vm.loadavg: %w", err)
	}
	scale := float64(binary.LittleEndian.Uint64(b[16:]))
	if scale == 0 {
		return Load{}, fmt.Errorf("sysinfo: vm.loadavg: no scale")
	}
	v := func(i int) float64 { return float64(binary.LittleEndian.Uint32(b[4*i:])) / scale }
	return Load{v(0), v(1), v(2)}, nil
}

func readUptime(ctx context.Context) (time.Duration, error) {
	b, err := sysctlBytes("kern.boottime", 16) // struct timeval
	if err != nil {
		return 0, fmt.Errorf("sysinfo: kern.boottime: %w", err)
	}
	boot := time.Unix(int64(binary.LittleEndian.Uint64(b[0:])), int64(int32(binary.LittleEndian.Uint32(b[8:])))*1000)
	return max(0, time.Since(boot)), nil
}

func readDiskIO(context.Context) ([]DiskIO, error) { return nil, ErrUnsupported }

func readNetIO(ctx context.Context) ([]NetIO, error) {
	rib, err := syscall.RouteRIB(netRtIfList2, 0)
	if err != nil {
		return nil, fmt.Errorf("sysinfo: interface list: %w", err)
	}
	names := map[int]string{}
	if ifs, err := net.Interfaces(); err == nil {
		for _, i := range ifs {
			names[i.Index] = i.Name
		}
	}
	var mib func(int) []byte
	if f, err := mach(); err == nil {
		mib = f.ifmibData
	}
	return parseIfList2(rib, names, mib), nil
}

// ifmibData returns the struct ifmibdata of the interface with that
// index (net.link.generic.ifdata), or nil.
func (f *machFuncs) ifmibData(index int) []byte {
	mib := [6]int32{ctlNet, pfLink, netlinkGeneric, ifmibIfData, int32(index), ifDataGeneral}
	buf := make([]byte, sizeofIfmibdata)
	n := uintptr(len(buf))
	r := ffi.Call(f.sysctl, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)), 0, 0)
	if int32(r) != 0 || n > uintptr(len(buf)) {
		return nil
	}
	return buf[:n]
}

func readSensors(context.Context) ([]Sensor, error) { return nil, ErrUnsupported }
