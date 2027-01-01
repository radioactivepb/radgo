package paint

import (
	"strings"
	"syscall"
)

// The video unit of a virtual Mac, as GitHub's runners are, now and then fails
// a picture (kIOReturnError) or stops answering (-19092). The same faults are
// skipped in radlib/video/decode.
func init() {
	runnerFault = func(err error) string {
		virtual, _ := syscall.SysctlUint32("kern.hv_vmm_present")
		if err == nil || virtual != 1 || !strings.Contains(err.Error(), "OSStatus -536870212") &&
			!strings.Contains(err.Error(), "OSStatus -19092") {
			return ""
		}
		return "the virtual machine's video unit failed: " + err.Error()
	}
}
