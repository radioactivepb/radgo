//go:build !linux && !windows && !darwin

package sysinfo

import (
	"context"
	"time"
)

func readHost(context.Context) (Host, error)     { return Host{}, ErrUnsupported }
func readMemory(context.Context) (Memory, error) { return Memory{}, ErrUnsupported }
func readCPU(context.Context) (CPU, error)       { return CPU{}, ErrUnsupported }
func readCPUTimes(context.Context) (CPUTimes, []CPUTimes, error) {
	return CPUTimes{}, nil, ErrUnsupported
}
func readLoad(context.Context) (Load, error)            { return Load{}, ErrUnsupported }
func readUptime(context.Context) (time.Duration, error) { return 0, ErrUnsupported }
func readDiskIO(context.Context) ([]DiskIO, error)      { return nil, ErrUnsupported }
func readNetIO(context.Context) ([]NetIO, error)        { return nil, ErrUnsupported }
func readSensors(context.Context) ([]Sensor, error)     { return nil, ErrUnsupported }
