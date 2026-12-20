package service

import (
	"testing"
	"unsafe"
)

// TestWindowsLayout checks the structure sizes against the Windows SDK
// for this GOARCH (run with GOARCH=386 for the 32-bit sizes).
func TestWindowsLayout(t *testing.T) {
	p64 := unsafe.Sizeof(uintptr(0)) == 8
	pick := func(a32, a64 uintptr) uintptr {
		if p64 {
			return a64
		}
		return a32
	}
	for _, tt := range []struct {
		name      string
		got, want uintptr
	}{
		{"SERVICE_STATUS", unsafe.Sizeof(serviceStatus{}), 28},
		{"SERVICE_STATUS_PROCESS", unsafe.Sizeof(serviceStatusProcess{}), 36},
		{"SERVICE_TABLE_ENTRYW", unsafe.Sizeof(serviceTableEntry{}), pick(8, 16)},
		{"SERVICE_DESCRIPTIONW", unsafe.Sizeof(serviceDescription{}), pick(4, 8)},
		{"SC_ACTION", unsafe.Sizeof(scAction{}), 8},
		{"SERVICE_FAILURE_ACTIONSW", unsafe.Sizeof(serviceFailureActions{}), pick(20, 40)},
		{"SERVICE_FAILURE_ACTIONS_FLAG", unsafe.Sizeof(serviceFailureActionsFlag{}), 4},
		{"QUERY_SERVICE_CONFIGW", unsafe.Sizeof(queryServiceConfig{}), pick(36, 64)},
		{"PROCESSENTRY32W", unsafe.Sizeof(processEntry32{}), pick(556, 568)},
		{"SERVICE_FAILURE_ACTIONSW.lpsaActions", unsafe.Offsetof(serviceFailureActions{}.SAActions), pick(16, 32)},
		{"QUERY_SERVICE_CONFIGW.lpServiceStartName", unsafe.Offsetof(queryServiceConfig{}.ServiceStartName), pick(28, 48)},
		{"PROCESSENTRY32W.th32ParentProcessID", unsafe.Offsetof(processEntry32{}.ParentProcessID), pick(24, 32)},
		{"PROCESSENTRY32W.szExeFile", unsafe.Offsetof(processEntry32{}.ExeFile), pick(36, 44)},
	} {
		if tt.got != tt.want {
			t.Errorf("%s: %d, want %d", tt.name, tt.got, tt.want)
		}
	}
}
