// Package sysinfo reports system-wide statistics and the identity of the
// operating system and machine: what an About dialog, a crash report, a
// status widget or a system monitor shows.
//
//	h, _ := sysinfo.ReadHost(ctx)      // "Ubuntu 24.04.1 LTS", kernel, arch, model
//	m, _ := sysinfo.ReadMemory(ctx)    // total, available, swap
//	c, _ := sysinfo.ReadCPU(ctx)       // model, cores, threads
//	u, _ := sysinfo.MeasureCPU(ctx, time.Second) // usage in percent, per core
//
// Counters (ReadCPUTimes, ReadDiskIO, ReadNetIO) are totals since boot;
// a monitor reads them on a timer and shows the difference between two
// reads (CPUTimes.UsageSince, or subtracting the byte counts and dividing
// by the time between the reads).
//
// Per-process figures are in sys/proc, mounted volumes and free space in
// sys/volume, and the battery in sys/power.
//
// Sources: on Linux /proc, /sys and /etc/os-release; on Windows
// RtlGetVersion, the registry, GetSystemTimes, NtQuerySystemInformation,
// GlobalMemoryStatusEx, GetIfTable2 and IOCTL_DISK_PERFORMANCE; on macOS
// sysctl, the routing socket's interface list and host_statistics64 and
// host_processor_info through sys/ffi.
//
// What each system lacks: Windows has no load average (ReadLoad returns
// ErrUnsupported). ReadSensors (temperatures and fans) reads Linux hwmon
// only and returns ErrUnsupported elsewhere; ReadDiskIO returns
// ErrUnsupported on macOS. Other systems return ErrUnsupported.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). The figures were compared with the system's own
// tools on Linux (one x86-64 virtual machine, kernel 6.18, Ubuntu 24.04),
// on a Windows 11 x64 PC and on a Mac (Apple silicon, macOS 27). That
// virtual machine has no DMI, so Host's Vendor and Model on Linux, and
// other architectures, are only tested against made-up trees. ReadSensors
// and its types are Experimental: no real sensor has been read.
package sysinfo

import (
	"context"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// ErrUnsupported is returned for figures the system offers no source for
// (or that this package does not read there). It matches
// errors.ErrUnsupported.
var ErrUnsupported = errs.Unsupported("sysinfo: not supported on this system")

// Host identifies the operating system and the machine. Fields the
// system does not report are empty.
type Host struct {
	// OSName is the system's name without the version: "Ubuntu",
	// "Fedora Linux", "macOS", "Windows 11 Pro".
	OSName string
	// OSID is a short lower-case identifier for scripts: the os-release
	// ID on Linux ("ubuntu", "fedora", "arch"), "macos" or "windows".
	OSID string
	// OSVersion is the version shown to users: "24.04", "14.2", "23H2".
	OSVersion string
	// OSBuild is the build: "23C64" on macOS, "22631.2861" on Windows,
	// the os-release BUILD_ID on Linux.
	OSBuild string
	// PrettyName is name and version together, for display:
	// "Ubuntu 24.04.1 LTS", "macOS 14.2", "Windows 11 Pro 23H2".
	PrettyName string
	// Kernel is the kernel release: "6.8.0-45-generic", "23.2.0" (Darwin),
	// "10.0.22631" (NT).
	Kernel string
	// Arch is the machine's architecture in GOARCH spelling ("amd64",
	// "arm64", "386", "arm"), which can differ from runtime.GOARCH when
	// a 32-bit or emulated program runs on it. Other values are passed
	// through as the system reports them.
	Arch string
	// Vendor and Model name the computer: "LENOVO" and "20XW0026GE",
	// "Apple" and "MacBookPro18,3", or "" and "Raspberry Pi 4 Model B
	// Rev 1.4" from a device tree.
	Vendor string
	Model  string
}

// Memory is the physical memory and swap in bytes.
type Memory struct {
	Total uint64
	// Available is what can be given to programs without swapping:
	// free memory plus caches the system can drop. This is the number
	// to adapt to; Free alone is misleadingly small on every system.
	Available uint64
	// Free is memory not used for anything, not even caches. Windows
	// does not tell it apart from Available.
	Free uint64
	// Used is Total - Available.
	Used uint64
	// SwapTotal and SwapFree are the swap space (the page files on
	// Windows).
	SwapTotal uint64
	SwapFree  uint64
}

// CPU describes the processors.
type CPU struct {
	// Model is the processor's marketing name, such as "AMD Ryzen 7
	// 5800X 8-Core Processor" or "Apple M2". It is empty when the system
	// does not say, as on many ARM Linux boards, whose /proc/cpuinfo
	// names the board (see Host.Model) but not the processor.
	Model string
	// Cores is the number of physical cores and Threads the number of
	// logical processors (hardware threads). Cores equals Threads when
	// the system does not tell them apart.
	Cores   int
	Threads int
}

// CPUTimes is how long processors spent in each state since boot. For
// the whole system it is the sum over all processors, so it grows by
// the number of processors each second. Fields a system does not report
// are zero. Each field stops growing at about 36 years (2^63/8 ns), so
// Total cannot overflow; a whole-system figure of a machine with many
// processors can reach that after a long uptime (Idle of 256 threads in
// about 50 days), after which the whole-system usage is no longer
// accurate; the per-processor figures still are.
type CPUTimes struct {
	User   time.Duration
	Nice   time.Duration // low-priority user time
	System time.Duration
	Idle   time.Duration
	IOWait time.Duration // idle while waiting for I/O (Linux)
	IRQ    time.Duration // hardware and software interrupts, DPCs
	Steal  time.Duration // taken by the hypervisor (Linux guests)
}

// Total returns the sum of all states.
func (t CPUTimes) Total() time.Duration {
	return t.User + t.Nice + t.System + t.Idle + t.IOWait + t.IRQ + t.Steal
}

// Busy returns the time not idle and not waiting for I/O.
func (t CPUTimes) Busy() time.Duration { return t.Total() - t.Idle - t.IOWait }

// UsageSince returns the share of time busy between prev and t, in
// percent from 0 to 100. It returns 0 when no time passed or the
// counters went backwards (another boot, a processor taken offline).
func (t CPUTimes) UsageSince(prev CPUTimes) float64 {
	total := t.Total() - prev.Total()
	busy := t.Busy() - prev.Busy()
	if total <= 0 || busy < 0 {
		return 0
	}
	return min(100, 100*float64(busy)/float64(total))
}

// CPUUsage is processor usage over an interval, in percent from 0 to 100.
type CPUUsage struct {
	Total   float64   // all processors together
	PerCore []float64 // each logical processor, in the system's order
}

// Load is the load average: the average number of runnable (and, on
// Linux, uninterruptibly waiting) threads over 1, 5 and 15 minutes.
type Load struct {
	One, Five, Fifteen float64
}

// DiskIO is the I/O counters of one disk since boot.
type DiskIO struct {
	// Name is the device: "sda", "nvme0n1" on Linux, "PhysicalDrive0"
	// on Windows.
	Name       string
	Reads      uint64 // completed read requests
	Writes     uint64 // completed write requests
	ReadBytes  uint64
	WriteBytes uint64
	// ReadTime and WriteTime are the summed time requests took.
	ReadTime  time.Duration
	WriteTime time.Duration
	// BusyTime is how long the disk had requests in flight (Linux; zero
	// elsewhere). Its growth over an interval divided by the interval is
	// the disk's utilisation.
	BusyTime time.Duration
}

// NetIO is the traffic counters of one network interface since it came
// up (usually since boot).
type NetIO struct {
	// Name is the interface name ("eth0", "en0"), or on Windows its
	// alias ("Ethernet", "Wi-Fi"), which the user may have chosen: think
	// of that before you send it, in a crash report for example.
	Name        string
	RecvBytes   uint64
	SentBytes   uint64
	RecvPackets uint64
	SentPackets uint64
	RecvErrors  uint64
	SentErrors  uint64
	RecvDrops   uint64
	SentDrops   uint64
}

// SensorKind is what a Sensor measures.
//
// Experimental: read only from made-up hwmon trees, never from a real sensor.
type SensorKind int

// Sensor kinds.
//
// Experimental: read only from made-up hwmon trees, never from a real sensor.
const (
	Temperature SensorKind = iota // degrees Celsius
	Fan                           // revolutions per minute
)

// String returns the kind as readable text.
func (k SensorKind) String() string {
	switch k {
	case Temperature:
		return "temperature"
	case Fan:
		return "fan"
	}
	return fmt.Sprintf("SensorKind(%d)", int(k))
}

// Sensor is one temperature or fan reading.
//
// Experimental: read only from made-up hwmon trees, never from a real sensor.
type Sensor struct {
	Kind SensorKind
	// Chip is the driver or chip reporting it ("coretemp", "k10temp",
	// "nvme", "thinkpad") and Label its own name for the reading
	// ("Package id 0", "Tctl", "Composite"), or "temp1"/"fan1" when it
	// has none.
	Chip  string
	Label string
	// Value is in degrees Celsius or RPM. High and Critical are the
	// chip's limits for temperatures (0 when unknown); for fans High is
	// the maximum speed when known.
	Value    float64
	High     float64
	Critical float64
}

// ReadHost returns the identity of the operating system and machine.
// Fields that cannot be found are left empty; the error is non-nil only
// when nothing could be found at all.
func ReadHost(ctx context.Context) (Host, error) { return readHost(ctx) }

// ReadMemory returns physical memory and swap.
func ReadMemory(ctx context.Context) (Memory, error) { return readMemory(ctx) }

// ReadCPU returns the processor model and counts.
func ReadCPU(ctx context.Context) (CPU, error) { return readCPU(ctx) }

// ReadCPUTimes returns the time spent in each state since boot for all
// processors together and for each logical processor. On Windows a
// machine with more than 64 logical processors reports only those of
// the program's processor group per core; total covers all of them.
func ReadCPUTimes(ctx context.Context) (total CPUTimes, perCore []CPUTimes, err error) {
	return readCPUTimes(ctx)
}

// DefaultInterval is the interval MeasureCPU uses when given zero.
const DefaultInterval = time.Second

// MeasureCPU reads the processor times, waits interval (DefaultInterval
// when zero or negative) or until ctx is done, reads them again and
// returns the usage in between. A monitor that refreshes on a timer
// should keep the last ReadCPUTimes result and use CPUTimes.UsageSince
// instead of blocking here. PerCore is nil when the number of processors
// changed meanwhile or is not known.
func MeasureCPU(ctx context.Context, interval time.Duration) (CPUUsage, error) {
	if interval <= 0 {
		interval = DefaultInterval
	}
	t0, p0, err := readCPUTimes(ctx)
	if err != nil {
		return CPUUsage{}, err
	}
	tm := time.NewTimer(interval)
	defer tm.Stop()
	select {
	case <-ctx.Done():
		return CPUUsage{}, fmt.Errorf("sysinfo: %w", ctx.Err())
	case <-tm.C:
	}
	t1, p1, err := readCPUTimes(ctx)
	if err != nil {
		return CPUUsage{}, err
	}
	return usageBetween(t0, t1, p0, p1), nil
}

func usageBetween(t0, t1 CPUTimes, p0, p1 []CPUTimes) CPUUsage {
	u := CPUUsage{Total: t1.UsageSince(t0)}
	if len(p0) == len(p1) && len(p1) > 0 {
		u.PerCore = make([]float64, len(p1))
		for i := range p1 {
			u.PerCore[i] = p1[i].UsageSince(p0[i])
		}
	}
	return u
}

// ReadLoad returns the load average. Windows has none and returns
// ErrUnsupported.
func ReadLoad(ctx context.Context) (Load, error) { return readLoad(ctx) }

// ReadUptime returns the time since the system booted. On macOS and
// Windows it includes time spent asleep; on Linux it does too
// (CLOCK_BOOTTIME).
func ReadUptime(ctx context.Context) (time.Duration, error) { return readUptime(ctx) }

// ReadDiskIO returns the I/O counters of each disk (whole disks, not
// partitions). Linux leaves out loop, RAM and zram devices, and
// device-mapper (dm-*, such as LVM and LUKS volumes) and software RAID
// (md*) devices, whose I/O is counted again on their member disks, so
// the counters can be summed. macOS returns
// ErrUnsupported. On Windows, reading the counters may need the disk
// performance counters enabled (they are by default).
func ReadDiskIO(ctx context.Context) ([]DiskIO, error) { return readDiskIO(ctx) }

// ReadNetIO returns the traffic counters of each network interface,
// loopback included. On Windows, filter drivers' pseudo-interfaces are
// left out, and so is any interface other than loopback that has
// neither sent nor received a byte (Windows lists dozens of idle
// pseudo-interfaces: ISATAP, Teredo, kernel debugging), so an adapter
// appears there once it first carries traffic.
func ReadNetIO(ctx context.Context) ([]NetIO, error) { return readNetIO(ctx) }

// ReadSensors returns the temperatures and fan speeds the system
// exposes, on a best-effort basis: many machines expose few or none, and
// a nil slice with a nil error means none were found. Only Linux (hwmon)
// is read; other systems return ErrUnsupported.
//
// Experimental: read only from made-up hwmon trees, never from a real sensor.
func ReadSensors(ctx context.Context) ([]Sensor, error) { return readSensors(ctx) }

// archName maps the names systems give their architecture to GOARCH.
func archName(s string) string {
	switch s {
	case "x86_64", "amd64", "AMD64", "x64":
		return "amd64"
	case "aarch64", "arm64", "ARM64", "aarch64_be":
		return "arm64"
	case "i386", "i486", "i586", "i686", "x86", "X86":
		return "386"
	case "armv7l", "armv6l", "armv8l", "arm", "ARM":
		return "arm"
	}
	return s
}
