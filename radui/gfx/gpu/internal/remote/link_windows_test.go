package remote

import (
	"syscall"
	"testing"
	"unsafe"
)

// The helper of a program for the console, as this one is, has no console:
// Windows would run one more process for it.
func TestNoConsole(t *testing.T) {
	d := openFake(t, "")
	h, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	helper, found := uint32(d.proc.cmd.Process.Pid), false
	e := syscall.ProcessEntry32{Size: uint32(unsafe.Sizeof(syscall.ProcessEntry32{}))}
	for err = syscall.Process32First(h, &e); err == nil; err = syscall.Process32Next(h, &e) {
		switch helper {
		case e.ProcessID:
			found = true
		case e.ParentProcessID:
			t.Errorf("the helper runs with %s", syscall.UTF16ToString(e.ExeFile[:]))
		}
	}
	if !found {
		t.Error("the helper isn't in the list of processes")
	}
}
