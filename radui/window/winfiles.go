package window

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Virtual files dropped on a window (radgo #65): Outlook's attachments and
// messages, files in zip folders and the like, which a source describes in
// a FileGroupDescriptorW and hands over in FileContents, with no file on
// disk. They are offered as a text/uri-list, and written to a private
// folder when the app takes it (dnd_windows.go). The names and contents
// come from another program and are untrusted. No Win32 calls, so it is
// tested on every platform.

// The bounds of one drop of virtual files. Past any of them nothing is
// dropped.
const (
	maxVirtualEntries = 1000    // files and folders described
	maxVirtualNodes   = 2000    // with the folders only the names imply
	maxVirtualBytes   = 1 << 30 // in all the files together
	// As maxStreamReads: four times the reads maxVirtualBytes needs,
	// for all the streams of the drop together.
	maxVirtualReads = 4 * maxVirtualBytes / streamChunk
	// maxNamePart is the longest file or folder name written, in UTF-16
	// units: NTFS takes 255, and " (2)" may still be added.
	maxNamePart = 200
)

// zoneInternet is the Zone.Identifier stream of a file from the Internet,
// which Windows and Office warn about before they run or open it.
const zoneInternet = "[ZoneTransfer]\r\nZoneId=3\r\n"

var errVirtualBounds = errors.New("window: virtual files over the bounds of a drop")

// dropNode is one file or folder to write.
type dropNode struct {
	path  string // below the drop's folder, with "/", every part safe
	dir   bool
	index int   // a file's place in the descriptor: FileContents' lindex
	size  int64 // -1 when the source does not say
}

// planDrop reads a FILEGROUPDESCRIPTORW and returns what to write for it,
// each folder before what is in it. It returns false, for no drop at all,
// for malformed or empty data, too many entries, and a name that points
// outside the folder: an absolute path, a drive, "..", or an empty part.
// Other names Windows cannot keep are changed (safeName), and of two files
// with one name the second gets " (2)".
func planDrop(mem []byte) ([]dropNode, bool) {
	if len(mem) < 4 {
		return nil, false
	}
	n := binary.LittleEndian.Uint32(mem)
	if n == 0 || n > maxVirtualEntries || len(mem) < 4+int(n)*fileDescSize {
		return nil, false
	}
	var nodes []dropNode
	// Names are compared without case, as NTFS does.
	taken := map[string]bool{}  // the paths of nodes
	dirs := map[string]string{} // a folder as described -> as written
	// add appends the node for name in the folder at parent and returns
	// its path.
	add := func(parent, name string, node dropNode) string {
		stem, ext := name, ""
		if i := strings.LastIndexByte(name, '.'); i > 0 && !node.dir {
			stem, ext = name[:i], name[i:]
		}
		p := joinSlash(parent, name)
		for i := 2; taken[strings.ToUpper(p)]; i++ {
			p = joinSlash(parent, stem+" ("+strconv.Itoa(i)+")"+ext)
		}
		taken[strings.ToUpper(p)] = true
		node.path = p
		nodes = append(nodes, node)
		return p
	}
	for i := range int(n) {
		f, dir := parseFileDesc(mem[4+i*fileDescSize:])
		parts, ok := safeParts(f.name, dir)
		if !ok {
			return nil, false
		}
		at, described := "", ""
		for k, part := range parts {
			if k == len(parts)-1 && !dir {
				add(at, part, dropNode{index: i, size: f.size})
				break
			}
			described = joinSlash(described, strings.ToUpper(part))
			p, ok := dirs[described]
			if !ok {
				p = add(at, part, dropNode{dir: true, index: i, size: -1})
				dirs[described] = p
			}
			at = p
		}
		if len(nodes) > maxVirtualNodes {
			return nil, false
		}
	}
	return nodes, true
}

func joinSlash(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}

// safeParts splits a descriptor's file name at its backslashes (and
// slashes, which Windows takes too) into names that can be written. A
// folder's name may end in one.
func safeParts(name string, dir bool) ([]string, bool) {
	name = strings.ReplaceAll(name, `\`, "/")
	if dir {
		name = strings.TrimSuffix(name, "/")
	}
	// A drive: "C:" or "C:/x". "A: minutes.msg" is a subject.
	if len(name) >= 2 && isASCIILetter(name[0]) && name[1] == ':' && (len(name) == 2 || name[2] == '/') {
		return nil, false
	}
	parts := strings.Split(name, "/")
	for i, p := range parts {
		s, ok := safeName(p)
		if !ok {
			return nil, false
		}
		parts[i] = s
	}
	return parts, true
}

// safeName makes one part of a path a name Windows keeps as it is, and
// false for a part that is empty or only dots and spaces (".." among
// them). Characters Windows does not take in a name become "_" (":" would
// name an alternate data stream), as do control characters and those
// that reorder text, which hide a file's real extension. Trailing dots
// and spaces, which Windows drops, are cut; a device's name gets "_" in
// front; a very long name is shortened, keeping its extension.
func safeName(part string) (string, bool) {
	part = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"|?*\/`, r) || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return '_'
		}
		return r
	}, strings.ToValidUTF8(part, "_"))
	part = strings.TrimRight(part, ". ")
	if part == "" {
		return "", false
	}
	if utf16Len(part) > maxNamePart {
		ext := ""
		if i := strings.LastIndexByte(part, '.'); i > 0 && utf16Len(part[i:]) <= 20 {
			part, ext = part[:i], part[i:]
		}
		n, room := 0, maxNamePart-utf16Len(ext)
		for i, r := range part {
			if n += utf16.RuneLen(r); n > room {
				part = part[:i]
				break
			}
		}
		part = strings.TrimRight(part, ". ") + ext
		if part == "" {
			return "", false
		}
	}
	// After shortening, which can leave a device's name.
	if reservedName(part) {
		part = "_" + part
	}
	return part, true
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// reservedName reports whether Windows takes name for a device, which it
// does whatever the extension ("con.txt", "NUL .log").
func reservedName(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$", "CLOCK$":
		return true
	}
	if len(base) < 4 || base[:3] != "COM" && base[:3] != "LPT" {
		return false
	}
	switch base[3:] {
	case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
		return true
	}
	return false
}

// dropBudget is what is left of a drop's bounds.
type dropBudget struct {
	bytes int64
	reads int
}

func newDropBudget() *dropBudget {
	return &dropBudget{bytes: maxVirtualBytes, reads: maxVirtualReads}
}

// take counts n bytes of a file.
func (b *dropBudget) take(n int64) error {
	if n < 0 || n > b.bytes {
		return errVirtualBounds
	}
	b.bytes -= n
	return nil
}

// copyStream copies a stream to w a chunk at a time, within the drop's
// bounds. read is IStream::Read: it fills buf and says how much of it,
// and whether that is the end.
func (b *dropBudget) copyStream(w io.Writer, read func(buf []byte) (n int, end bool, err error)) error {
	buf := make([]byte, streamChunk)
	for b.reads > 0 {
		b.reads--
		n, end, err := read(buf)
		if err != nil {
			return err
		}
		if n < 0 || n > len(buf) {
			return errVirtualBounds
		}
		if err := b.take(int64(n)); err != nil {
			return err
		}
		if _, err := w.Write(buf[:n]); err != nil {
			return err
		}
		if end || n == 0 {
			return nil
		}
	}
	return errVirtualBounds
}

// writeDrop writes nodes (planDrop) into dir, which is empty, and returns
// the paths of the top-level files and folders. file writes one file, at
// name in root; it must not replace one that is there. On any failure dir
// is removed: a drop is whole or nothing.
func writeDrop(dir string, nodes []dropNode, file func(root *os.Root, node dropNode) error) (top []string, err error) {
	root, err := os.OpenRoot(dir)
	if err == nil {
		for _, n := range nodes {
			if n.dir {
				err = root.Mkdir(n.path, 0o700)
			} else {
				err = file(root, n)
			}
			if err != nil {
				break
			}
			if !strings.Contains(n.path, "/") {
				top = append(top, filepath.Join(dir, n.path))
			}
		}
		root.Close() // Windows does not remove an open folder
	}
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return top, nil
}

// addFileList adds text/uri-list, for virtual files, to the types of a
// drag: first, as for files on disk, but last for a single picture, so
// that what takes the first type it knows still takes the picture.
func addFileList(mimes []string, picture string) []string {
	if picture != "" {
		return append(mimes, mimeURIList)
	}
	return append([]string{mimeURIList}, mimes...)
}
