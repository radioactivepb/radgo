//go:build darwin

package volume

import (
	"os"
	"strings"
	"syscall"
)

// Mount flags from <sys/mount.h>.
const (
	mntRdonly     = 0x00000001
	mntRemovable  = 0x00000200
	mntLocal      = 0x00001000
	mntDontBrowse = 0x00100000
	mntNoWait     = 2
)

func list() ([]Volume, error) {
	var buf []syscall.Statfs_t
	for range 4 {
		n, err := getfsstat(nil)
		if err != nil {
			return nil, err
		}
		if n > DefaultMaxMounts {
			return nil, ErrTooLarge
		}
		buf = make([]syscall.Statfs_t, n+8)
		m, err := getfsstat(buf)
		if err != nil {
			return nil, err
		}
		if m < len(buf) {
			return unhidden(volumesFromStatfs(buf[:m])), nil
		}
		// More mounts appeared between the calls: ask again.
	}
	return unhidden(volumesFromStatfs(buf)), nil
}

func volumesFromStatfs(sts []syscall.Statfs_t) []Volume {
	out := make([]Volume, 0, len(sts))
	for i := range sts {
		st := &sts[i]
		v := Volume{
			MountPoint: cstr(st.Mntonname[:]),
			Device:     cstr(st.Mntfromname[:]),
			Type:       cstr(st.Fstypename[:]),
			ReadOnly:   st.Flags&mntRdonly != 0,
			Removable:  st.Flags&mntRemovable != 0,
			Network:    st.Flags&mntLocal == 0,
		}
		switch v.Type {
		case "devfs", "autofs", "nullfs":
			v.System = true
			v.Network = false
		}
		if st.Flags&mntDontBrowse != 0 {
			v.System = true
		}
		if v.MountPoint == "/" {
			v.System = false
		}
		if rest, ok := strings.CutPrefix(v.MountPoint, "/Volumes/"); ok && !strings.Contains(rest, "/") {
			v.Label = rest
		}
		out = append(out, v)
	}
	return out
}

func cstr(b []int8) string {
	n := 0
	for n < len(b) && b[n] != 0 {
		n++
	}
	s := make([]byte, n)
	for i := range n {
		s[i] = byte(b[i])
	}
	return string(s)
}

// holding asks the system which volume real is on. A path on macOS can
// lead into another volume without saying so (#598), so its name alone
// does not tell; it is used only if the system's answer is not in vols.
func holding(vols []Volume, real string) (Volume, bool) {
	var st syscall.Statfs_t
	for {
		err := syscall.Statfs(real, &st)
		if err == syscall.EINTR {
			continue
		}
		if err == nil {
			if v, ok := mountedAt(vols, cstr(st.Mntonname[:])); ok {
				return v, true
			}
		}
		return containing(vols, real, false)
	}
}

func spaceOf(path string) (Space, error) {
	var st syscall.Statfs_t
	for {
		err := syscall.Statfs(path, &st)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return Space{}, &os.PathError{Op: "statfs", Path: path, Err: err}
		}
		break
	}
	unit := uint64(st.Bsize)
	return Space{Total: st.Blocks * unit, Free: st.Bfree * unit, Available: st.Bavail * unit}, nil
}
