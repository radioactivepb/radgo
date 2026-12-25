package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// helpers returns the ids of this process's children.
func helpers() []int {
	list, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer syscall.CloseHandle(list)
	var pids []int
	e := syscall.ProcessEntry32{Size: uint32(unsafe.Sizeof(syscall.ProcessEntry32{}))}
	for err := syscall.Process32First(list, &e); err == nil; err = syscall.Process32Next(list, &e) {
		if int(e.ParentProcessID) == os.Getpid() {
			pids = append(pids, int(e.ProcessID))
		}
	}
	return pids
}

var (
	suspendProcess = win32.NewDLL("ntdll.dll").Proc("NtSuspendProcess")
	memoryInfo     = win32.NewDLL("kernel32.dll").Proc("K32GetProcessMemoryInfo")
)

func open(pid int, access uint32, do func(syscall.Handle) error) error {
	h, err := syscall.OpenProcess(access, false, uint32(pid))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	return do(h)
}

// suspend stops a process as if it hung.
func suspend(pid int) error {
	const suspendResume = 0x800
	return open(pid, suspendResume, func(h syscall.Handle) error {
		if r, _, _ := suspendProcess.Call(uintptr(h)); int32(r) < 0 {
			return fmt.Errorf("NtSuspendProcess: %#x", uint32(r))
		}
		return nil
	})
}

// memory returns the private memory of a process.
func memory(pid int) string {
	var m struct {
		Size, Faults                                                 uint32
		PeakSet, Set, PeakPaged, Paged, PeakNon, Non, Page, PeakPage uintptr
		Private                                                      uintptr
	}
	m.Size = uint32(unsafe.Sizeof(m))
	const limited = 0x1000
	err := open(pid, limited|syscall.PROCESS_QUERY_INFORMATION, func(h syscall.Handle) error {
		_, _, _ = memoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&m)), unsafe.Sizeof(m))
		return nil
	})
	if err != nil || m.Private == 0 {
		return "?"
	}
	return fmt.Sprintf("%.1f MB", float64(m.Private)/(1<<20))
}
