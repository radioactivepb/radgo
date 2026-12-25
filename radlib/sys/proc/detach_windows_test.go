package proc

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// setJobLimits sets the limit flags of a job.
func setJobLimits(job uintptr, flags uint32) error {
	var info [18]uint64 // JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info[2] = uint64(flags)
	size := uintptr(112)
	if ptrSize == 8 {
		size = 144
	}
	r, _, err := kernel32.Proc("SetInformationJobObject").Call(job, jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info[0])), size)
	if r == 0 {
		return fmt.Errorf("SetInformationJobObject: %w", err)
	}
	return nil
}

// A program started from a job that is ended with all its processes lives
// on if the job lets it leave, and starts in any case.
func TestStartDetachedJob(t *testing.T) {
	const killOnJobClose = 0x2000
	for _, c := range []struct {
		name    string
		flags   uint32
		outlive bool
	}{
		{"may leave", killOnJobClose | jobObjectLimitBreakawayOK, true},
		{"may not leave", killOnJobClose, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			job, _, err := procCreateJobObjectW.Call(0, 0)
			if job == 0 {
				t.Fatal(err)
			}
			closed := false
			closeJob := func() {
				if !closed {
					closed = true
					syscall.CloseHandle(syscall.Handle(job))
				}
			}
			defer closeJob()
			if err := setJobLimits(job, c.flags); err != nil {
				t.Fatal(err)
			}
			// The launcher waits for a line, so that it is in the job
			// before it starts the program.
			launcher := procHelperCmd("launchwait")
			in, err := launcher.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			launcher.Stdout = &out
			if err := launcher.Start(); err != nil {
				t.Fatal(err)
			}
			h, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(launcher.Process.Pid))
			if err == nil {
				var r uintptr
				if r, _, err = procAssignProcessToJobObject.Call(job, uintptr(h)); r != 0 {
					err = nil
				}
				syscall.CloseHandle(h)
			}
			if err != nil {
				launcher.Process.Kill()
				launcher.Wait()
				t.Fatal("job:", err)
			}
			fmt.Fprintln(in, "go")
			if err := launcher.Wait(); err != nil {
				t.Fatalf("%v: %s", err, out.String())
			}
			pid, err := strconv.Atoi(strings.TrimSpace(out.String()))
			if err != nil {
				t.Fatalf("the launcher said %q", out.String())
			}
			p, err := os.FindProcess(pid) // holds the PID
			if err != nil {
				t.Fatal(err)
			}
			defer p.Kill()
			closeJob()
			// A process that goes with its job may take a while to; one that
			// outlives it is given time to show that it does.
			end := time.Now().Add(30 * time.Second)
			if c.outlive {
				end = time.Now().Add(500 * time.Millisecond)
			}
			for time.Now().Before(end) {
				if _, err := Find(pid); err != nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if _, err := Find(pid); (err == nil) != c.outlive {
				t.Errorf("after the job ended: %v; want it running: %v", err, c.outlive)
			}
		})
	}
}
