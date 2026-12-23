package elevate

import "syscall"

const (
	stNoSUID  = 0x2        // ST_NOSUID in statfs f_flags
	fuseMagic = 0x65735546 // FUSE_SUPER_MAGIC
)

// acl: nothing to read, see unixFS.
func (osUnixFS) acl(string) ([]macACE, error) { return nil, nil }

func (osUnixFS) statfs(p string) (unixMount, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(p, &st); err != nil {
		return unixMount{}, err
	}
	return unixMount{NoSUID: int64(st.Flags)&stNoSUID != 0, FUSE: uint32(st.Type) == fuseMagic}, nil
}
