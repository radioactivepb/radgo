//go:build linux

package sysinfo

import (
	"context"
	"fmt"
	"os"
	"syscall"
	"time"
)

var rootFS = os.DirFS("/")

func readHost(ctx context.Context) (Host, error) {
	h, err := linuxHost(rootFS)
	var u syscall.Utsname
	if syscall.Uname(&u) == nil {
		h.Arch = archName(utsString(u.Machine[:]))
		if h.Kernel == "" {
			h.Kernel = utsString(u.Release[:])
		}
	}
	if h.Kernel != "" {
		err = nil // uname found something after all
	}
	return h, err
}

// utsString converts a Utsname field ([65]int8 or [65]uint8 by arch).
func utsString[T int8 | uint8](b []T) string {
	s := make([]byte, 0, len(b))
	for _, c := range b {
		if c == 0 {
			break
		}
		s = append(s, byte(c))
	}
	return string(s)
}

func readProc(name string) ([]byte, error) {
	b, err := readLimited(rootFS, name, maxFileSize)
	if err != nil {
		return nil, fmt.Errorf("sysinfo: %w", err)
	}
	return b, nil
}

func readMemory(ctx context.Context) (Memory, error) {
	b, err := readProc("proc/meminfo")
	if err != nil {
		return Memory{}, err
	}
	return parseMeminfo(b)
}

func readCPU(ctx context.Context) (CPU, error) {
	b, err := readProc("proc/cpuinfo")
	if err != nil {
		return CPU{}, err
	}
	stat, _ := readProc("proc/stat")
	return linuxCPU(rootFS, parseCPUInfo(b), stat), nil
}

func readCPUTimes(ctx context.Context) (CPUTimes, []CPUTimes, error) {
	b, err := readProc("proc/stat")
	if err != nil {
		return CPUTimes{}, nil, err
	}
	return parseStat(b)
}

func readLoad(ctx context.Context) (Load, error) {
	b, err := readProc("proc/loadavg")
	if err != nil {
		return Load{}, err
	}
	return parseLoadavg(b)
}

func readUptime(ctx context.Context) (time.Duration, error) {
	b, err := readProc("proc/uptime")
	if err != nil {
		return 0, err
	}
	return parseUptime(b)
}

func readDiskIO(ctx context.Context) ([]DiskIO, error) {
	disks, err := linuxDisks(rootFS)
	if err != nil {
		return nil, fmt.Errorf("sysinfo: disks: %w", err)
	}
	b, err := readProc("proc/diskstats")
	if err != nil {
		return nil, err
	}
	return parseDiskstats(b, func(n string) bool { return disks[n] }), nil
}

func readNetIO(ctx context.Context) ([]NetIO, error) {
	b, err := readProc("proc/net/dev")
	if err != nil {
		return nil, err
	}
	return parseNetDev(b), nil
}

func readSensors(ctx context.Context) ([]Sensor, error) { return hwmonSensors(rootFS) }
