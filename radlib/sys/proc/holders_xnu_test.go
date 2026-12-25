//go:build amd64 || arm64

package proc

import (
	"testing"
	"unsafe"
)

// The structures of XNU's bsd/sys/proc_info.h that Holders reads, field
// for field. Go lays them out as C does on amd64 and arm64, so the
// offsets in holders_xnu.go are checked on any such system.
type (
	xnuShortBSDInfo struct {
		pid, ppid, pgid, status uint32
		comm                    [16]byte // MAXCOMLEN
		flags                   uint32
		uid, gid, ruid, rgid    uint32
		svuid, svgid, rfu       uint32
	}
	xnuFDInfo struct {
		fd     int32
		fdType uint32
	}
	xnuFileInfo struct {
		openFlags, status uint32
		offset            int64
		fdType            int32
		guardFlags        uint32
	}
	xnuVinfoStat struct {
		dev              uint32
		mode, nlink      uint16
		ino              uint64
		uid, gid         uint32
		times            [8]int64 // access, change, status, birth
		size, blocks     int64
		blksize          int32
		flags, gen, rdev uint32
		spare            [2]int64
	}
	xnuVnodeInfo struct {
		stat  xnuVinfoStat
		vtype int32
		pad   int32
		fsid  [2]int32
	}
	xnuVnodeInfoPath struct {
		vi   xnuVnodeInfo
		path [1024]byte // MAXPATHLEN
	}
	xnuRegionInfo struct {
		protection, maxProtection, inheritance, flags uint32
		offset                                        uint64
		behavior, userWiredCount, userTag             uint32
		pagesResident, pagesSharedNowPrivate          uint32
		pagesSwappedOut, pagesDirtied                 uint32
		refCount, shadowDepth, shareMode              uint32
		privatePagesResident, sharedPagesResident     uint32
		objID, depth                                  uint32
		address, size                                 uint64
	}
	xnuVnodeFDInfoWithPath struct {
		file xnuFileInfo
		v    xnuVnodeInfoPath
	}
	xnuRegionWithPathInfo struct {
		region xnuRegionInfo
		v      xnuVnodeInfoPath
	}
)

func TestHoldersXNULayout(t *testing.T) {
	var (
		s xnuShortBSDInfo
		d xnuFDInfo
		f xnuVnodeFDInfoWithPath
		r xnuRegionWithPathInfo
	)
	for _, c := range []struct {
		name      string
		got, want uintptr
	}{
		{"proc_bsdshortinfo", unsafe.Sizeof(s), sizeofShortBSDInfo},
		{"pbsi_status", unsafe.Offsetof(s.status), offsetShortStatus},
		{"pbsi_flags", unsafe.Offsetof(s.flags), offsetShortFlags},
		{"pbsi_uid", unsafe.Offsetof(s.uid), offsetShortUID},
		{"proc_fdinfo", unsafe.Sizeof(d), sizeofFDInfo},
		{"proc_fdtype", unsafe.Offsetof(d.fdType), offsetFDType},
		{"vnode_fdinfowithpath", unsafe.Sizeof(f), sizeofVnodeFDInfoWithPath},
		{"pvip.vip_path", unsafe.Offsetof(f.v) + unsafe.Offsetof(f.v.path), offsetFDPath},
		{"proc_regionwithpathinfo", unsafe.Sizeof(r), sizeofRegionWithPathInfo},
		{"pri_address", unsafe.Offsetof(r.region.address), offsetRegionAddress},
		{"pri_size", unsafe.Offsetof(r.region.size), offsetRegionSize},
		{"prp_vip.vip_path", unsafe.Offsetof(r.v) + unsafe.Offsetof(r.v.path), offsetRegionPath},
		{"MAXPATHLEN", unsafe.Sizeof(r.v.path), xnuMaxPathLen},
		// Cwd's, in proc_darwin.go: proc_vnodepathinfo is two of these.
		{"proc_vnodepathinfo", 2 * unsafe.Sizeof(xnuVnodeInfoPath{}), 2352},
		{"pvi_cdir.vip_path", unsafe.Sizeof(xnuVnodeInfo{}), 152},
	} {
		if c.got != c.want {
			t.Errorf("%s: %d, the code has %d", c.name, c.got, c.want)
		}
	}
}
