//go:build windows

package dirs

import (
	"syscall"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/win32"
)

var (
	procSHGetKnownFolderPath = win32.NewDLL("shell32.dll").Proc("SHGetKnownFolderPath")
	procCoTaskMemFree        = win32.NewDLL("ole32.dll").Proc("CoTaskMemFree")
)

type guid struct {
	d1     uint32
	d2, d3 uint16
	d4     [8]byte
}

// The KNOWNFOLDERIDs of the folders Windows has (KnownFolders.h).
var folderIDs = map[Folder]*guid{
	Desktop:   {0xb4bfcc3a, 0xdb2c, 0x424c, [8]byte{0xb0, 0x29, 0x7f, 0xe9, 0x9a, 0x87, 0xc6, 0x41}},
	Documents: {0xfdd39ad0, 0x238f, 0x46af, [8]byte{0xad, 0xb4, 0x6c, 0x85, 0x48, 0x03, 0x69, 0xc7}},
	Downloads: {0x374de290, 0x123f, 0x4565, [8]byte{0x91, 0x64, 0x39, 0xc4, 0x92, 0x5e, 0x46, 0x7b}},
	Music:     {0x4bd8d571, 0x6d19, 0x48d3, [8]byte{0xbe, 0x97, 0x42, 0x22, 0x20, 0x08, 0x0e, 0x43}},
	Pictures:  {0x33e28130, 0x4e1e, 0x4676, [8]byte{0x83, 0x5a, 0x98, 0x39, 0x5c, 0x3b, 0xc3, 0xbb}},
	Videos:    {0x18989b1d, 0x99b5, 0x455b, [8]byte{0x84, 0x1c, 0xab, 0x7c, 0x74, 0xe4, 0xdd, 0xfc}},
}

// kfFlagDontVerify answers without checking that the folder exists, as
// the other systems' answers don't either.
const kfFlagDontVerify = 0x00004000

// knownFolder asks the shell where one of the user's folders is. It
// follows redirection (OneDrive's folder backup, Group Policy, a folder
// moved in Explorer), which the folder's name under the home directory
// does not. It returns "" for folders Windows does not know or on error.
func knownFolder(f Folder) string {
	id := folderIDs[f]
	fn, free := procSHGetKnownFolderPath.Addr(), procCoTaskMemFree.Addr()
	if id == nil || fn == 0 || free == 0 {
		return ""
	}
	var p *uint16
	// syscall.SyscallN keeps &p and id alive and cannot move the stack.
	hr, _, _ := syscall.SyscallN(fn, uintptr(unsafe.Pointer(id)), kfFlagDontVerify, 0, uintptr(unsafe.Pointer(&p)))
	if p == nil {
		return ""
	}
	defer syscall.SyscallN(free, uintptr(unsafe.Pointer(p)))
	if int32(hr) < 0 {
		return ""
	}
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}
