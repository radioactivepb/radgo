//go:build windows

package sysinfo

import (
	"context"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	kernel32                     = win32.NewDLL("kernel32.dll")
	procGlobalMemoryStatusEx     = kernel32.Proc("GlobalMemoryStatusEx")
	procGetSystemTimes           = kernel32.Proc("GetSystemTimes")
	procGetTickCount64           = kernel32.Proc("GetTickCount64")
	procGetNativeSystemInfo      = kernel32.Proc("GetNativeSystemInfo")
	procIsWow64Process2          = kernel32.Proc("IsWow64Process2")
	procGetActiveProcessorCount  = kernel32.Proc("GetActiveProcessorCount")
	procGetLogicalProcessorInfoX = kernel32.Proc("GetLogicalProcessorInformationEx")
	ntdll                        = win32.NewDLL("ntdll.dll")
	procRtlGetVersion            = ntdll.Proc("RtlGetVersion")
	procNtQuerySystemInformation = ntdll.Proc("NtQuerySystemInformation")
	iphlpapi                     = win32.NewDLL("iphlpapi.dll")
	procGetIfTable2              = iphlpapi.Proc("GetIfTable2")
	procFreeMibTable             = iphlpapi.Proc("FreeMibTable")
)

const (
	keyCurrentVersion = `SOFTWARE\Microsoft\Windows NT\CurrentVersion`
	keyBIOS           = `HARDWARE\DESCRIPTION\System\BIOS`
	keyCPU0           = `HARDWARE\DESCRIPTION\System\CentralProcessor\0`

	allProcessorGroups                     = 0xffff
	relationProcessorCore                  = 0
	systemProcessorPerformanceInformation  = 8
	systemPageFileInformation              = 18
	statusInfoLengthMismatch               = 0xC0000004
	sizeofProcessorPerformanceInformation  = 48
	ioctlDiskPerformance                   = 0x70020
	sizeofDiskPerformance                  = 88
	maxPhysicalDrives                      = 64
	hundredNs                              = 100 * time.Nanosecond
	osVersionInfoExSize                    = 284
	processorArchIntel, processorArchARM   = 0, 5
	processorArchAMD64, processorArchARM64 = 9, 12
)

func regString(key, value string) string {
	s, err := win32.RegString(win32.HKEY_LOCAL_MACHINE, key, value)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func readHost(ctx context.Context) (Host, error) {
	h := Host{OSID: "windows", OSName: "Windows"}
	var vi [osVersionInfoExSize]byte
	binary.LittleEndian.PutUint32(vi[0:], osVersionInfoExSize)
	r, _, _ := procRtlGetVersion.Call(uintptr(unsafe.Pointer(&vi[0])))
	if r != 0 {
		return h, fmt.Errorf("sysinfo: RtlGetVersion: %#x", uint32(r))
	}
	major := binary.LittleEndian.Uint32(vi[4:])
	minor := binary.LittleEndian.Uint32(vi[8:])
	build := binary.LittleEndian.Uint32(vi[12:])
	h.Kernel = fmt.Sprintf("%d.%d.%d", major, minor, build)
	h.OSBuild = strconv.FormatUint(uint64(build), 10)
	if ubr, err := win32.RegDWORD(win32.HKEY_LOCAL_MACHINE, keyCurrentVersion, "UBR"); err == nil {
		h.OSBuild += "." + strconv.FormatUint(uint64(ubr), 10)
	}
	if p := regString(keyCurrentVersion, "ProductName"); p != "" {
		h.OSName = p
	}
	// Windows 11 kept "Windows 10" in ProductName.
	if build >= 22000 && strings.HasPrefix(h.OSName, "Windows 10") {
		h.OSName = "Windows 11" + strings.TrimPrefix(h.OSName, "Windows 10")
	}
	h.OSVersion = regString(keyCurrentVersion, "DisplayVersion")
	if h.OSVersion == "" {
		h.OSVersion = regString(keyCurrentVersion, "ReleaseId")
	}
	h.PrettyName = strings.TrimSpace(h.OSName + " " + h.OSVersion)
	h.Arch = nativeArch()
	h.Vendor = cleanDMI(regString(keyBIOS, "SystemManufacturer"))
	h.Model = cleanDMI(regString(keyBIOS, "SystemProductName"))
	return h, nil
}

// systemInfo returns SYSTEM_INFO as GetNativeSystemInfo fills it: the
// architecture at 0, the page size at 4.
func systemInfo() (si [64]byte) { // SYSTEM_INFO is 36 or 48 bytes
	procGetNativeSystemInfo.Call(uintptr(unsafe.Pointer(&si[0])))
	return si
}

// nativeArch returns the machine's architecture. GetNativeSystemInfo
// tells an x86 or x64 program emulated on ARM64 that it is on an x86 or
// x64 machine; IsWow64Process2 (Windows 10 1511) does not.
func nativeArch() string {
	if procIsWow64Process2.Find() == nil {
		var process, native uint16
		const currentProcess = ^uintptr(0)
		if r, _, _ := procIsWow64Process2.Call(currentProcess, uintptr(unsafe.Pointer(&process)), uintptr(unsafe.Pointer(&native))); r != 0 {
			if a := machineArch(native); a != "" {
				return a
			}
		}
	}
	si := systemInfo()
	switch binary.LittleEndian.Uint16(si[0:]) {
	case processorArchAMD64:
		return "amd64"
	case processorArchARM64:
		return "arm64"
	case processorArchIntel:
		return "386"
	case processorArchARM:
		return "arm"
	}
	return ""
}

// pageFiles returns the size of the page files and the part of them not
// in use, in bytes.
func pageFiles() (total, free uint64, ok bool) {
	for size := 4 << 10; size <= 1<<20; size *= 2 {
		buf := make([]byte, size)
		var n uint32
		st, _, _ := procNtQuerySystemInformation.Call(systemPageFileInformation,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n)))
		if uint32(st) == statusInfoLengthMismatch {
			continue
		}
		if int32(st) < 0 {
			break
		}
		t, used := parsePageFiles(buf[:min(int(n), len(buf))])
		si := systemInfo()
		page := uint64(binary.LittleEndian.Uint32(si[4:]))
		return t * page, (t - used) * page, true
	}
	return 0, 0, false
}

func readMemory(ctx context.Context) (Memory, error) {
	var ms [64]byte // MEMORYSTATUSEX
	binary.LittleEndian.PutUint32(ms[0:], 64)
	if r, _, err := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms[0]))); r == 0 {
		return Memory{}, fmt.Errorf("sysinfo: GlobalMemoryStatusEx: %w", err)
	}
	u := func(off int) uint64 { return binary.LittleEndian.Uint64(ms[off:]) }
	totalPhys, availPhys := u(8), u(16)
	m := Memory{Total: totalPhys, Available: min(availPhys, totalPhys), Free: min(availPhys, totalPhys)}
	m.Used = m.Total - m.Available
	// Not from ullTotalPageFile and ullAvailPageFile: those are the
	// commit limit and what is left of it, which say nothing about how
	// much of the page files holds data.
	m.SwapTotal, m.SwapFree, _ = pageFiles()
	return m, nil
}

func readCPU(ctx context.Context) (CPU, error) {
	c := CPU{Model: regString(keyCPU0, "ProcessorNameString")}
	r, _, _ := procGetActiveProcessorCount.Call(allProcessorGroups)
	c.Threads = int(uint32(r))
	c.Cores = c.Threads
	var n uint32
	procGetLogicalProcessorInfoX.Call(relationProcessorCore, 0, uintptr(unsafe.Pointer(&n)))
	if n > 0 && n < 16<<20 {
		buf := make([]byte, n)
		if r, _, _ := procGetLogicalProcessorInfoX.Call(relationProcessorCore, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r != 0 {
			cores := 0
			for off := 0; off+8 <= int(n); {
				size := int(binary.LittleEndian.Uint32(buf[off+4:]))
				if size <= 0 || off+size > int(n) {
					break
				}
				cores++
				off += size
			}
			if cores > 0 {
				c.Cores = cores
			}
		}
	}
	if c.Threads == 0 {
		return c, fmt.Errorf("sysinfo: GetActiveProcessorCount failed")
	}
	return c, nil
}

func filetime(b []byte) time.Duration {
	return time.Duration(min(binary.LittleEndian.Uint64(b), uint64(maxCPUState/hundredNs))) * hundredNs
}

func readCPUTimes(ctx context.Context) (CPUTimes, []CPUTimes, error) {
	var idle, kernel, user [8]byte
	if r, _, err := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle[0])), uintptr(unsafe.Pointer(&kernel[0])), uintptr(unsafe.Pointer(&user[0]))); r == 0 {
		return CPUTimes{}, nil, fmt.Errorf("sysinfo: GetSystemTimes: %w", err)
	}
	// Kernel time includes idle time.
	i, k := filetime(idle[:]), filetime(kernel[:])
	total := CPUTimes{User: filetime(user[:]), Idle: i, System: max(0, k-i)}

	r, _, _ := procGetActiveProcessorCount.Call(allProcessorGroups)
	n := min(int(uint32(r)), maxEntries)
	if n <= 0 {
		return total, nil, nil
	}
	buf := make([]byte, n*sizeofProcessorPerformanceInformation)
	var got uint32
	st, _, _ := procNtQuerySystemInformation.Call(systemProcessorPerformanceInformation,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&got)))
	if int32(st) < 0 {
		return total, nil, nil
	}
	per := make([]CPUTimes, 0, int(got)/sizeofProcessorPerformanceInformation)
	for off := 0; off+sizeofProcessorPerformanceInformation <= int(got) && off+sizeofProcessorPerformanceInformation <= len(buf); off += sizeofProcessorPerformanceInformation {
		b := buf[off:]
		i, k, u := filetime(b[0:]), filetime(b[8:]), filetime(b[16:])
		irq := filetime(b[24:]) + filetime(b[32:]) // DPC and interrupt time
		per = append(per, CPUTimes{User: u, Idle: i, IRQ: irq, System: max(0, k-i-irq)})
	}
	return total, per, nil
}

func readLoad(context.Context) (Load, error) { return Load{}, ErrUnsupported }

func readUptime(ctx context.Context) (time.Duration, error) {
	lo, hi, _ := procGetTickCount64.Call()
	ms := uint64(lo)
	if unsafe.Sizeof(uintptr(0)) == 4 { // 64-bit result in EDX:EAX
		ms |= uint64(hi) << 32
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func readDiskIO(ctx context.Context) ([]DiskIO, error) {
	var out []DiskIO
	for i := range maxPhysicalDrives {
		if err := ctx.Err(); err != nil {
			return out, fmt.Errorf("sysinfo: %w", err)
		}
		name := "PhysicalDrive" + strconv.Itoa(i)
		p, _ := syscall.UTF16PtrFromString(`\\.\` + name)
		// No access rights are needed for IOCTL_DISK_PERFORMANCE.
		h, err := syscall.CreateFile(p, 0, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
		if err != nil {
			continue
		}
		var dp [sizeofDiskPerformance]byte
		var n uint32
		err = syscall.DeviceIoControl(h, ioctlDiskPerformance, nil, 0, &dp[0], uint32(len(dp)), &n, nil)
		syscall.CloseHandle(h)
		if err != nil || n < 56 {
			continue
		}
		u := func(off int) uint64 { return binary.LittleEndian.Uint64(dp[off:]) }
		out = append(out, DiskIO{
			Name:       name,
			ReadBytes:  u(0),
			WriteBytes: u(8),
			ReadTime:   filetime(dp[16:]),
			WriteTime:  filetime(dp[24:]),
			Reads:      uint64(binary.LittleEndian.Uint32(dp[40:])),
			Writes:     uint64(binary.LittleEndian.Uint32(dp[44:])),
		})
	}
	return out, nil
}

func readNetIO(ctx context.Context) ([]NetIO, error) {
	var table unsafe.Pointer
	if r, _, _ := procGetIfTable2.Call(uintptr(unsafe.Pointer(&table))); r != 0 {
		return nil, fmt.Errorf("sysinfo: GetIfTable2: %w", syscall.Errno(r))
	}
	defer procFreeMibTable.Call(uintptr(table))
	// MIB_IF_TABLE2: ULONG NumEntries, then the rows aligned to 8.
	n := int(*(*uint32)(table))
	if n <= 0 {
		return nil, nil
	}
	rows := unsafe.Slice((*byte)(unsafe.Add(table, 8)), min(n, maxEntries)*sizeofMibIfRow2)
	return parseIfRows(rows), nil
}

func readSensors(context.Context) ([]Sensor, error) { return nil, ErrUnsupported }
