package service

// Windows structures, defined on every platform so their sizes are
// tested for 386, amd64 and arm64 everywhere. Pointers are uintptr.

// serviceStatus is SERVICE_STATUS.
type serviceStatus struct {
	ServiceType             uint32
	CurrentState            uint32
	ControlsAccepted        uint32
	Win32ExitCode           uint32
	ServiceSpecificExitCode uint32
	CheckPoint              uint32
	WaitHint                uint32
}

// serviceStatusProcess is SERVICE_STATUS_PROCESS.
type serviceStatusProcess struct {
	serviceStatus
	ProcessID    uint32
	ServiceFlags uint32
}

// serviceTableEntry is SERVICE_TABLE_ENTRYW.
type serviceTableEntry struct {
	ServiceName *uint16
	ServiceProc uintptr
}

// serviceDescription is SERVICE_DESCRIPTIONW.
type serviceDescription struct {
	Description *uint16
}

// scAction is SC_ACTION.
type scAction struct {
	Type  uint32
	Delay uint32 // milliseconds
}

// serviceFailureActions is SERVICE_FAILURE_ACTIONSW.
type serviceFailureActions struct {
	ResetPeriod uint32 // seconds
	RebootMsg   *uint16
	Command     *uint16
	Actions     uint32
	SAActions   *scAction
}

// serviceFailureActionsFlag is SERVICE_FAILURE_ACTIONS_FLAG.
type serviceFailureActionsFlag struct {
	FailureActionsOnNonCrashFailures int32
}

// queryServiceConfig is QUERY_SERVICE_CONFIGW.
type queryServiceConfig struct {
	ServiceType      uint32
	StartType        uint32
	ErrorControl     uint32
	BinaryPathName   uintptr
	LoadOrderGroup   uintptr
	TagID            uint32
	Dependencies     uintptr
	ServiceStartName uintptr
	DisplayName      uintptr
}

// processEntry32 is PROCESSENTRY32W.
type processEntry32 struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

// SCM constants.
const (
	scManagerConnect       = 0x0001
	scManagerCreateService = 0x0002

	serviceQueryConfig   = 0x0001
	serviceChangeConfig  = 0x0002
	serviceQueryStatus   = 0x0004
	serviceStart         = 0x0010
	serviceStop          = 0x0020
	servicePauseContinue = 0x0040
	accessDelete         = 0x10000
	serviceAllAccess     = 0xF01FF

	serviceWin32OwnProcess = 0x10
	serviceAutoStart       = 2
	serviceDemandStart     = 3
	serviceErrorNormal     = 1

	serviceConfigDescription        = 1
	serviceConfigFailureActions     = 2
	serviceConfigFailureActionsFlag = 4
	scActionRestart                 = 1

	serviceControlStop        = 1
	serviceControlInterrogate = 4
	serviceControlShutdown    = 5
	serviceControlParamChange = 6

	serviceAcceptStop        = 0x1
	serviceAcceptShutdown    = 0x4
	serviceAcceptParamChange = 0x8

	serviceStopped         = 1
	serviceStartPending    = 2
	serviceStopPending     = 3
	serviceRunning         = 4
	serviceContinuePending = 5
	servicePausePending    = 6
	servicePaused          = 7

	scStatusProcessInfo = 0

	errAccessDenied                   = 5
	errInsufficientBuffer             = 122
	errCallNotImplemented             = 120
	errServiceAlreadyRunning          = 1056
	errInvalidServiceControl          = 1052
	errServiceCannotAcceptCtrl        = 1061
	errServiceNotActive               = 1062
	errFailedServiceControllerConnect = 1063
	errServiceSpecificError           = 1066
	errServiceDoesNotExist            = 1060
	errServiceMarkedForDelete         = 1072
	errServiceExists                  = 1073
	errFileNotFound                   = 2
)
