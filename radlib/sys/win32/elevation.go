package win32

// ShellExecuteInfo is SHELLEXECUTEINFOW, the argument of ShellExecuteEx.
// ShellExecuteEx sets Size. With SEE_MASK_NOCLOSEPROCESS
// in Mask, Process holds the started process (if any) when the call
// returns; the caller closes it.
type ShellExecuteInfo struct {
	Size       uint32
	Mask       uint32
	Wnd        HWND
	Verb       *uint16
	File       *uint16
	Parameters *uint16
	Directory  *uint16
	Show       int32
	InstApp    HINSTANCE
	IDList     uintptr
	Class      *uint16
	KeyClass   HKEY
	HotKey     uint32
	Icon       Handle // union with hMonitor
	Process    Handle
}

// SEE_MASK_* values for ShellExecuteInfo.Mask.
const (
	SEE_MASK_NOCLOSEPROCESS = 0x00000040 // return the process in Process
	SEE_MASK_NOASYNC        = 0x00000100 // finish before returning
	SEE_MASK_FLAG_NO_UI     = 0x00000400 // no error dialogs
)

// Named pipe values for CreateNamedPipe.
const (
	PIPE_ACCESS_INBOUND           = 0x00000001
	PIPE_ACCESS_OUTBOUND          = 0x00000002
	PIPE_ACCESS_DUPLEX            = 0x00000003
	FILE_FLAG_FIRST_PIPE_INSTANCE = 0x00080000
	FILE_FLAG_OVERLAPPED          = 0x40000000
	PIPE_TYPE_BYTE                = 0x00000000
	PIPE_READMODE_BYTE            = 0x00000000
	PIPE_WAIT                     = 0x00000000
	PIPE_REJECT_REMOTE_CLIENTS    = 0x00000008
	ERROR_PIPE_CONNECTED          = 535
	ERROR_IO_PENDING              = 997
	ERROR_CANCELLED               = 1223
)

// Values for opening a pipe as a client with CreateFile: the server may
// identify the client but not act as it (SECURITY_IDENTIFICATION).
const (
	SECURITY_SQOS_PRESENT   = 0x00100000
	SECURITY_IDENTIFICATION = 0x00010000
)

// Security information flags for GetKernelObjectSecurity.
const (
	OWNER_SECURITY_INFORMATION = 0x00000001
	DACL_SECURITY_INFORMATION  = 0x00000004
)

// Drive types from GetDriveType.
const (
	DRIVE_UNKNOWN     = 0
	DRIVE_NO_ROOT_DIR = 1
	DRIVE_REMOVABLE   = 2
	DRIVE_FIXED       = 3
	DRIVE_REMOTE      = 4
	DRIVE_CDROM       = 5
	DRIVE_RAMDISK     = 6
)

// Process access rights for OpenProcess.
const (
	PROCESS_QUERY_LIMITED_INFORMATION = 0x00001000
	SYNCHRONIZE                       = 0x00100000
)
