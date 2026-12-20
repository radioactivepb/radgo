package volume

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
)

// mountEntry is one line of Linux's /proc/<pid>/mountinfo (proc(5)):
//
//	36 35 98:0 /mnt1 /mnt/parent rw,noatime master:1 - ext3 /dev/root rw,errors=continue
//
// ID, parent ID, major:minor, root, mount point, mount options, optional
// fields, "-", type, source, super block options.
type mountEntry struct {
	dev        string // "major:minor"
	mountPoint string
	opts       string
	fsType     string
	source     string
	superOpts  string
}

// maxMountinfoLine bounds one line: three paths of up to PATH_MAX
// (4096) bytes, each up to four times longer escaped, and options.
const maxMountinfoLine = 64 << 10

// parseMountinfo reads mountinfo lines from r. Lines that do not parse
// are skipped. It reads at most maxSize bytes and maxMounts entries
// and returns ErrTooLarge past either.
func parseMountinfo(r io.Reader, maxSize int64, maxMounts int) ([]mountEntry, error) {
	lr := &io.LimitedReader{R: r, N: maxSize + 1}
	sc := bufio.NewScanner(lr)
	sc.Buffer(make([]byte, 0, 4096), maxMountinfoLine)
	var out []mountEntry
	for sc.Scan() {
		if lr.N <= 0 {
			return nil, ErrTooLarge
		}
		e, ok := parseMountinfoLine(sc.Bytes())
		if !ok {
			continue
		}
		if len(out) >= maxMounts {
			return nil, ErrTooLarge
		}
		out = append(out, e)
	}
	if lr.N <= 0 {
		return nil, ErrTooLarge
	}
	if err := sc.Err(); err != nil {
		if err == bufio.ErrTooLong {
			return nil, fmt.Errorf("volume: mountinfo line too long: %w", ErrTooLarge)
		}
		return nil, fmt.Errorf("volume: reading mountinfo: %w", err)
	}
	return out, nil
}

func parseMountinfoLine(line []byte) (mountEntry, bool) {
	f := strings.Fields(string(line))
	// At least 6 fields before the separator and 3 after it.
	sep := -1
	for i := 6; i < len(f); i++ {
		if f[i] == "-" {
			sep = i
			break
		}
	}
	if sep < 0 || len(f) < sep+3 {
		return mountEntry{}, false
	}
	e := mountEntry{
		dev:        f[2],
		mountPoint: unescapeOctal(f[4]),
		opts:       f[5],
		fsType:     unescapeOctal(f[sep+1]),
		source:     unescapeOctal(f[sep+2]),
	}
	if len(f) > sep+3 {
		e.superOpts = f[sep+3]
	}
	if e.mountPoint == "" || e.mountPoint[0] != '/' {
		return mountEntry{}, false
	}
	return e, true
}

// unescapeOctal undoes the kernel's \ooo escapes of space, tab, newline
// and backslash in mountinfo fields.
func unescapeOctal(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && isOctal(s[i+1]) && isOctal(s[i+2]) && isOctal(s[i+3]) && s[i+1] <= '3' {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOctal(c byte) bool { return '0' <= c && c <= '7' }

// unescapeUdev undoes udev's \xHH escapes in /dev/disk/by-label names
// (blkid_encode_string: "/" and other unsafe bytes, and spaces, are
// written as \x2f, \x20).
func unescapeUdev(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if hi, ok := unhex(s[i+2]); ok {
				if lo, ok := unhex(s[i+3]); ok {
					b.WriteByte(hi<<4 | lo)
					i += 3
					continue
				}
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func unhex(c byte) (byte, bool) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', true
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, true
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// hasOpt reports whether the comma-separated option list has o.
func hasOpt(list, o string) bool {
	for list != "" {
		var cur string
		cur, list, _ = strings.Cut(list, ",")
		if cur == o {
			return true
		}
	}
	return false
}

// Linux file system types with no storage of their own.
var linuxSystemTypes = map[string]bool{
	"proc": true, "sysfs": true, "devtmpfs": true, "devpts": true,
	"tmpfs": true, "ramfs": true, "cgroup": true, "cgroup2": true,
	"securityfs": true, "pstore": true, "efivarfs": true, "bpf": true,
	"debugfs": true, "tracefs": true, "configfs": true, "fusectl": true,
	"mqueue": true, "hugetlbfs": true, "autofs": true, "binfmt_misc": true,
	"rpc_pipefs": true, "nsfs": true, "selinuxfs": true, "nfsd": true,
	"fuse.portal": true, "fuse.gvfsd-fuse": true, "fuse.lxcfs": true,
}

// Linux file system types that live on another machine.
var linuxNetworkTypes = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true,
	"ncpfs": true, "afs": true, "coda": true, "ceph": true,
	"glusterfs": true, "lustre": true, "gpfs": true, "davfs": true,
	"fuse.sshfs": true, "fuse.rclone": true, "fuse.s3fs": true,
	"fuse.glusterfs": true, "fuse.ceph": true, "fuse.davfs2": true,
}

// linuxSystemPath reports whether a mount point is under the system's
// own trees.
func linuxSystemPath(mp string) bool {
	if mp == "/run/media" || strings.HasPrefix(mp, "/run/media/") {
		return false
	}
	for _, p := range [...]string{"/proc", "/sys", "/dev", "/run", "/snap"} {
		if mp == p || strings.HasPrefix(mp, p+"/") {
			return true
		}
	}
	return false
}

// volumesFromMountinfo turns mountinfo entries into volumes, keeping
// only the last mount on each mount point. label and removable look up
// the extra facts for a source device and a "major:minor" pair.
func volumesFromMountinfo(es []mountEntry, label func(source string) string, removable func(dev string) bool) []Volume {
	last := make(map[string]int, len(es))
	for i, e := range es {
		last[e.mountPoint] = i
	}
	out := make([]Volume, 0, len(last))
	for i, e := range es {
		if last[e.mountPoint] != i {
			continue
		}
		v := Volume{
			MountPoint: e.mountPoint,
			Device:     e.source,
			Type:       e.fsType,
			ReadOnly:   hasOpt(e.opts, "ro") || hasOpt(e.superOpts, "ro"),
			Network:    linuxNetworkTypes[e.fsType],
		}
		v.System = e.mountPoint != "/" && (linuxSystemTypes[e.fsType] || linuxSystemPath(e.mountPoint))
		if !v.Network && !v.System && strings.HasPrefix(e.source, "/dev/") {
			v.Label = label(e.source)
			v.Removable = removable(e.dev)
		}
		out = append(out, v)
	}
	return out
}

// trimNUL returns b up to its first NUL byte, as a string.
func trimNUL(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}
