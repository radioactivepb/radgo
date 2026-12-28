//go:build windows

package win32

import (
	"syscall"
	"unsafe"
)

var procSHGetKnownFolderPath = shell32.Proc("SHGetKnownFolderPath")

// Known folder IDs (KnownFolders.h) for SHGetKnownFolderPath.
var (
	// FOLDERID_UserProgramFiles is the per-user program folder,
	// %LOCALAPPDATA%\Programs.
	FOLDERID_UserProgramFiles = GUID{0x5cd7aee2, 0x2219, 0x4a67, [8]byte{0xb8, 0x5d, 0x6c, 0x9c, 0xe1, 0x56, 0x60, 0xcb}}
	// FOLDERID_Programs is the user's Start Menu Programs folder.
	FOLDERID_Programs = GUID{0xa77f5d77, 0x2e2b, 0x44c3, [8]byte{0xa6, 0xa2, 0xab, 0xa6, 0x01, 0x05, 0x4a, 0x51}}
	// FOLDERID_ProgramFiles is the program folder of every user, for
	// programs of this process's architecture.
	FOLDERID_ProgramFiles = GUID{0x905e63b6, 0xc1bf, 0x494e, [8]byte{0xb2, 0x9c, 0x65, 0xb7, 0x32, 0xd3, 0xd2, 0x1a}}
	// FOLDERID_CommonPrograms is every user's Start Menu Programs folder.
	FOLDERID_CommonPrograms = GUID{0x0139d44e, 0x6afe, 0x49f2, [8]byte{0x86, 0x90, 0x3d, 0xaf, 0xca, 0xe6, 0xff, 0xb8}}
	// FOLDERID_ProgramData is where programs keep data for every user.
	FOLDERID_ProgramData = GUID{0x62ab5d82, 0xfdc1, 0x4dc3, [8]byte{0xa9, 0xdd, 0x07, 0x0d, 0x1d, 0x49, 0x5d, 0x97}}
	// FOLDERID_Desktop is the user's Desktop.
	FOLDERID_Desktop = GUID{0xb4bfcc3a, 0xdb2c, 0x424c, [8]byte{0xb0, 0x29, 0x7f, 0xe9, 0x9a, 0x87, 0xc6, 0x41}}
	// FOLDERID_LocalAppData is %LOCALAPPDATA%.
	FOLDERID_LocalAppData = GUID{0xf1b32785, 0x6fba, 0x4fcf, [8]byte{0x9d, 0x55, 0x7b, 0x8e, 0x7f, 0x15, 0x70, 0x91}}
)

// KNOWN_FOLDER_FLAG values for SHGetKnownFolderPath.
const (
	KF_FLAG_CREATE      = 0x00008000
	KF_FLAG_DONT_VERIFY = 0x00004000
)

// SHGetKnownFolderPath returns the path of a known folder for the
// current user. It follows folder redirection (OneDrive backup, Group
// Policy, a folder moved in Explorer).
func SHGetKnownFolderPath(id *GUID, flags uint32) (string, error) {
	if err := procSHGetKnownFolderPath.Find(); err != nil {
		return "", err
	}
	if err := procCoTaskMemFree.Find(); err != nil {
		return "", err
	}
	var p *uint16
	r, _, _ := procSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(id)), uintptr(flags), 0, uintptr(unsafe.Pointer(&p)))
	if p != nil {
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	}
	if hr := HRESULT(int32(uint32(r))); hr < 0 {
		return "", hr
	}
	if p == nil {
		return "", syscall.EINVAL
	}
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n)), nil
}
