package elevate

import (
	"errors"
	"strings"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

func (osUnixFS) statfs(p string) (unixMount, error) {
	const (
		mntNoSUID          = 0x8
		mntLocal           = 0x1000
		mntIgnoreOwnership = 0x200000
	)
	var st syscall.Statfs_t
	if err := syscall.Statfs(p, &st); err != nil {
		return unixMount{}, err
	}
	name := make([]byte, 0, len(st.Fstypename))
	for _, c := range st.Fstypename {
		if c == 0 {
			break
		}
		name = append(name, byte(c))
	}
	return unixMount{
		NoSUID:          st.Flags&mntNoSUID != 0,
		FUSE:            strings.Contains(strings.ToLower(string(name)), "fuse"),
		Remote:          st.Flags&mntLocal == 0,
		IgnoreOwnership: st.Flags&mntIgnoreOwnership != 0,
		OwnerUID:        int(st.Owner),
	}, nil
}

// acl reads p's access list with getattrlist, which unlike the acl_*
// functions tells "none" from "could not read it" without errno.
func (osUnixFS) acl(p string) ([]macACE, error) {
	const (
		attrExtendedSecurity = 0x00400000 // ATTR_CMN_EXTENDED_SECURITY
		optNoFollow          = 0x1        // FSOPT_NOFOLLOW
		optFullSize          = 0x4        // FSOPT_REPORT_FULLSIZE
	)
	sys, err := libSystem()
	if err != nil {
		return nil, err
	}
	fn, err := sys.Sym("getattrlist")
	if err != nil {
		return nil, err
	}
	// struct attrlist: the count of the five bitmaps after it.
	list := &struct {
		count, reserved               uint16
		common, volume, dir, file, fk uint32
	}{count: 5, common: attrExtendedSecurity}
	path, err := syscall.BytePtrFromString(p)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 8<<10) // the largest list takes 3 KiB
	f := new(ffi.Frame).Ptr(unsafe.Pointer(path)).Ptr(unsafe.Pointer(list)).
		Ptr(unsafe.Pointer(&buf[0])).Int(uintptr(len(buf))).Int(optNoFollow | optFullSize)
	if err := f.Call(fn); err != nil {
		return nil, err
	}
	if int32(f.R0) != 0 {
		return nil, errors.New("cannot be read")
	}
	return parseAttrACL(buf)
}

func libSystem() (ffi.Library, error) {
	return ffi.Open("/usr/lib/libSystem.B.dylib", ffi.RTLD_NOW)
}
