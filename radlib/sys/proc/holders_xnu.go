package proc

// What Holders reads on macOS, from <sys/proc_info.h> (XNU,
// bsd/sys/proc_info.h). The sizes and offsets are the same on amd64 and
// arm64. This file is built everywhere so that a test can check them
// against the structures on any system.
const (
	// proc_pidinfo flavors.
	procPidListFDs        = 1
	procPidRegionPathInfo = 8
	procPidTShortBSDInfo  = 13 // answered for every user's processes

	// proc_pidfdinfo flavor, and the descriptor type it applies to.
	procPidFDVnodePathInfo = 2
	proxFDTypeVnode        = 1

	procFlagInExit = 4 // PROC_FLAG_INEXIT in pbsi_flags

	xnuMaxPathLen = 1024

	// struct proc_bsdshortinfo
	sizeofShortBSDInfo = 64
	offsetShortStatus  = 12
	offsetShortFlags   = 32
	offsetShortUID     = 36

	// struct proc_fdinfo
	sizeofFDInfo = 8
	offsetFDType = 4

	// struct vnode_fdinfowithpath
	sizeofVnodeFDInfoWithPath = 1200
	offsetFDPath              = 176

	// struct proc_regionwithpathinfo
	sizeofRegionWithPathInfo = 1272
	offsetRegionAddress      = 80
	offsetRegionSize         = 88
	offsetRegionPath         = 248
)
