//go:build windows

package volume

import (
	"os"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	kernel32                              = win32.NewDLL("kernel32.dll")
	procGetLogicalDrives                  = kernel32.Proc("GetLogicalDrives")
	procGetDriveTypeW                     = kernel32.Proc("GetDriveTypeW")
	procGetVolumeInformationW             = kernel32.Proc("GetVolumeInformationW")
	procGetVolumeNameForVolumeMountPointW = kernel32.Proc("GetVolumeNameForVolumeMountPointW")
	procGetDiskFreeSpaceExW               = kernel32.Proc("GetDiskFreeSpaceExW")
	mpr                                   = win32.NewDLL("mpr.dll")
	procWNetGetConnectionW                = mpr.Proc("WNetGetConnectionW")
)

// Drive types (GetDriveType) and volume flags (GetVolumeInformation).
const (
	driveRemovable = 2
	driveFixed     = 3
	driveRemote    = 4
	driveCDROM     = 5
	driveRAMDisk   = 6

	fileReadOnlyVolume = 0x00080000
)

func list() ([]Volume, error) {
	mask, _, err := procGetLogicalDrives.Call()
	if mask == 0 {
		return nil, err
	}
	var out []Volume
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		if v, ok := driveVolume(root); ok {
			out = append(out, v)
		}
	}
	return out, nil
}

// driveVolume describes the drive at root ("C:\"), or reports false
// for a drive with no medium.
func driveVolume(root string) (Volume, bool) {
	p, _ := syscall.UTF16PtrFromString(root)
	t, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(p)))
	v := Volume{MountPoint: root}
	switch t {
	case driveRemovable, driveCDROM:
		v.Removable = true
	case driveRemote:
		// Asking a mapped network drive for its label can block for a
		// long time when the server is gone, so only its share is read.
		v.Network = true
		v.Device = netConnection(root[:2])
		return v, true
	case driveFixed, driveRAMDisk:
	default:
		return v, false // no root folder, or unknown
	}
	var label, fsName [261]uint16
	var flags uint32
	r, _, _ := procGetVolumeInformationW.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)), 0, 0,
		uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&fsName[0])), uintptr(len(fsName)))
	if r == 0 {
		return v, false // no medium in the drive
	}
	v.Label = syscall.UTF16ToString(label[:])
	v.Type = syscall.UTF16ToString(fsName[:])
	v.ReadOnly = flags&fileReadOnlyVolume != 0
	var name [64]uint16
	r, _, _ = procGetVolumeNameForVolumeMountPointW.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	if r != 0 {
		v.Device = syscall.UTF16ToString(name[:])
	}
	return v, true
}

// netConnection returns the share a drive ("Z:") is mapped to, or "".
func netConnection(drive string) string {
	p, _ := syscall.UTF16PtrFromString(drive)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	r, _, _ := procWNetGetConnectionW.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if r != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// spaceOf asks GetDiskFreeSpaceEx, which takes folders only: for a file
// it asks about the folder that holds it.
func spaceOf(path string) (Space, error) {
	sp, err := folderSpace(path)
	if err != nil {
		if dir, ok := folderOf(path); ok {
			if of, err := folderSpace(dir); err == nil {
				return of, nil
			}
		}
	}
	return sp, err
}

func folderSpace(path string) (Space, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return Space{}, &os.PathError{Op: "GetDiskFreeSpaceEx", Path: path, Err: err}
	}
	var sp Space
	r, _, err := procGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&sp.Available)), uintptr(unsafe.Pointer(&sp.Total)),
		uintptr(unsafe.Pointer(&sp.Free)))
	if r == 0 {
		return Space{}, &os.PathError{Op: "GetDiskFreeSpaceEx", Path: path, Err: err}
	}
	return sp, nil
}
