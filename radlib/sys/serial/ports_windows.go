//go:build windows

package serial

import (
	"errors"
	"sort"
	"syscall"
	"unsafe"
)

var (
	advapi32         = syscall.NewLazyDLL("advapi32.dll")
	procRegEnumValue = advapi32.NewProc("RegEnumValueW")
)

// ports reads HKLM\HARDWARE\DEVICEMAP\SERIALCOMM, where serial drivers
// list the COM names of the ports that are present.
func ports() ([]string, error) {
	path, _ := syscall.UTF16PtrFromString(`HARDWARE\DEVICEMAP\SERIALCOMM`)
	var k syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, path, 0, syscall.KEY_READ, &k); err != nil {
		if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
			return nil, nil // no serial driver has registered a port
		}
		return nil, err
	}
	defer syscall.RegCloseKey(k)
	if err := procRegEnumValue.Find(); err != nil {
		return nil, err
	}
	var out []string
	name := make([]uint16, 16384)
	data := make([]uint16, 256)
	for i := uint32(0); i < 4096; i++ {
		nlen := uint32(len(name))
		dlen := uint32(len(data) * 2)
		var typ uint32
		r, _, _ := procRegEnumValue.Call(uintptr(k), uintptr(i),
			uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&nlen)), 0,
			uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&dlen)))
		switch syscall.Errno(r) {
		case 0:
		case 259: // ERROR_NO_MORE_ITEMS
			sort.Strings(out)
			return out, nil
		case 234: // ERROR_MORE_DATA: not a port name
			continue
		default:
			return out, syscall.Errno(r)
		}
		if typ != syscall.REG_SZ || dlen < 2 {
			continue
		}
		if s := syscall.UTF16ToString(data[:dlen/2]); s != "" {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out, nil
}
