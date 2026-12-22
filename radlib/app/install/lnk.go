package install

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf16"
)

// maxShortcut bounds how much of a .lnk file is read; the shell's own
// are a few kilobytes.
const maxShortcut = 1 << 20

// ansiText decodes text in the ANSI code page (set on Windows).
var ansiText = func(b []byte) string { return string(b) }

// ourShortcut reports whether r is a shortcut, at one of the two places
// Install names for the app, to the program at target. The shell rewrites a
// .lnk on its own (seen on Windows 11: a corrected relative path, two
// minutes after Install), so its hash does not tell whether it is still
// Install's; what it starts does.
func (rs *roots) ourShortcut(path string, r io.Reader, target string) bool {
	if target == "" || !strings.HasSuffix(path, ".lnk") || !slices.Contains(rs.owned, path) {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(r, maxShortcut+1))
	if err != nil || len(b) > maxShortcut {
		return false
	}
	got := lnkTarget(b)
	if got == "" || !localPath(got) {
		return false
	}
	if samePathName(got, target) {
		return true
	}
	// The same file under an 8.3 short name.
	gi, err1 := os.Stat(got)
	ti, err2 := os.Stat(target)
	return err1 == nil && err2 == nil && os.SameFile(gi, ti)
}

// lnkTarget returns the local path a .lnk file names in its LinkInfo
// (MS-SHLLINK 2.3), or "" when it has none or is malformed.
func lnkTarget(b []byte) string {
	const (
		headerSize     = 0x4C
		hasIDList      = 1 << 0
		hasLinkInfo    = 1 << 1
		localBasePath  = 1 << 0 // VolumeIDAndLocalBasePath
		unicodeHeader  = 0x24   // a LinkInfoHeaderSize with the Unicode offsets
		linkInfoFields = 0x1C
	)
	le := binary.LittleEndian
	if len(b) < headerSize || le.Uint32(b) != headerSize {
		return ""
	}
	flags := le.Uint32(b[0x14:])
	b = b[headerSize:]
	if flags&hasIDList != 0 {
		if len(b) < 2 || len(b)-2 < int(le.Uint16(b)) {
			return ""
		}
		b = b[2+int(le.Uint16(b)):]
	}
	if flags&hasLinkInfo == 0 || len(b) < linkInfoFields {
		return ""
	}
	size, header := le.Uint32(b), le.Uint32(b[4:])
	if size < linkInfoFields || uint64(size) > uint64(len(b)) || le.Uint32(b[8:])&localBasePath == 0 {
		return ""
	}
	b = b[:size]
	if header >= unicodeHeader && size >= unicodeHeader {
		base, ok := lnkUTF16(b, le.Uint32(b[0x1C:]))
		suffix, ok2 := lnkUTF16(b, le.Uint32(b[0x20:]))
		if ok && ok2 && base != "" {
			return base + suffix
		}
	}
	base, ok := lnkANSI(b, le.Uint32(b[0x10:]))
	suffix, ok2 := lnkANSI(b, le.Uint32(b[0x18:]))
	if !ok || !ok2 {
		return ""
	}
	return base + suffix
}

// lnkANSI reads the NUL-terminated string at off.
func lnkANSI(b []byte, off uint32) (string, bool) {
	if off == 0 || uint64(off) >= uint64(len(b)) {
		return "", false
	}
	s, _, ok := bytes.Cut(b[off:], []byte{0})
	if !ok {
		return "", false
	}
	return ansiText(s), true
}

// lnkUTF16 reads the NUL-terminated UTF-16 string at off.
func lnkUTF16(b []byte, off uint32) (string, bool) {
	if off == 0 || uint64(off) >= uint64(len(b)) {
		return "", false
	}
	var u []uint16
	for b = b[off:]; len(b) >= 2; b = b[2:] {
		c := binary.LittleEndian.Uint16(b)
		if c == 0 {
			return string(utf16.Decode(u)), true
		}
		u = append(u, c)
	}
	return "", false
}
