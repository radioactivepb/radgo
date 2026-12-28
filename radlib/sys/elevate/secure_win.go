package elevate

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
)

// The Windows secure-location rule (design section 8.1, SR0 B1) as a
// pure function over winFS, so it is tested on every system with fake
// tables. Start runs it on handles it holds open (SR0 I2).

// Access rights (winnt.h) the rule looks at.
const (
	fileWriteData       = 0x0002 // FILE_ADD_FILE on a folder
	fileAppendData      = 0x0004 // FILE_ADD_SUBDIRECTORY on a folder
	fileWriteEA         = 0x0010
	fileDeleteChild     = 0x0040
	fileWriteAttributes = 0x0100
	rightDelete         = 0x00010000
	rightWriteDAC       = 0x00040000
	rightWriteOwner     = 0x00080000

	genericRead    = 0x80000000
	genericWrite   = 0x40000000
	genericExecute = 0x20000000
	genericAll     = 0x10000000

	fileGenericRead    = 0x00120089
	fileGenericWrite   = 0x00120116
	fileGenericExecute = 0x001200A0
	fileAllAccess      = 0x001F01FF
)

// What no untrusted SID may be granted (section 8.1 items 2-4).
const (
	// The program file: changing its content, streams or attributes,
	// deleting or renaming it, or its access list or owner.
	badFile = fileWriteData | fileAppendData | fileWriteEA | fileWriteAttributes | rightDelete | rightWriteDAC | rightWriteOwner
	// Its folder: also adding a file (DLL planting) or a subfolder
	// (pad.exe.local redirection).
	badExeDir = fileWriteData | fileAppendData | fileDeleteChild | rightDelete | rightWriteDAC | rightWriteOwner
	// A folder between the drive root and the program's folder: removing
	// or renaming what is in it, or itself.
	badAncestor = fileDeleteChild | rightDelete | rightWriteDAC | rightWriteOwner
	// The drive root cannot be renamed, so DELETE there does not matter.
	badRoot = fileDeleteChild | rightWriteDAC | rightWriteOwner
)

// File attributes and drive types the rule reads.
const (
	fileAttrDirectory = 0x10
	fileAttrReparse   = 0x400
	driveFixed        = 3
)

// The SIDs trusted to change the path: SYSTEM, BUILTIN\Administrators,
// NT SERVICE\TrustedInstaller. Everyone else is "the user" for the rule
// (B1 "Who"): it also covers another standard user of a shared PC.
var trustedSIDs = map[string]bool{
	"S-1-5-18":     true,
	"S-1-5-32-544": true,
	"S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464": true,
}

var sidNames = map[string]string{
	"S-1-1-0":      "Everyone",
	"S-1-3-0":      "CREATOR OWNER",
	"S-1-3-1":      "CREATOR GROUP",
	"S-1-3-4":      "OWNER RIGHTS",
	"S-1-5-4":      "INTERACTIVE",
	"S-1-5-11":     "Authenticated Users",
	"S-1-5-32-545": "Users",
}

func sidName(s string) string {
	if n := sidNames[s]; n != "" {
		return n
	}
	if s == "" {
		return "no owner"
	}
	return s
}

// ACE types and flags (winnt.h).
const (
	aceAllowed               = 0x0
	aceDenied                = 0x1
	aceAllowedObject         = 0x5
	aceDeniedObject          = 0x6
	aceAllowedCallback       = 0x9
	aceDeniedCallback        = 0xA
	aceAllowedCallbackObject = 0xB
	aceDeniedCallbackObject  = 0xC
	aceObjectInherit         = 0x01
	aceContainerInherit      = 0x02
	aceInheritOnly           = 0x08
)

const (
	sidCreatorOwner = "S-1-3-0"
	sidCreatorGroup = "S-1-3-1"
)

// winACE is one access control entry.
type winACE struct {
	Type  byte
	Flags byte
	Mask  uint32
	SID   string
}

// winObject is what the rule reads about one file or folder.
type winObject struct {
	Owner    string
	NullDACL bool // no DACL: everyone has every right
	DACL     []winACE
	Attrs    uint32 // FILE_ATTRIBUTE_*
}

// winFS reads the system for the rule. Paths are the ones the rule
// passes: the program and each folder above it, as named in p.
type winFS interface {
	driveType(root string) uint32         // GetDriveTypeW of `X:\`
	finalPath(p string) (string, error)   // GetFinalPathNameByHandleW of the program
	object(p string) (winObject, error)   // owner, DACL and attributes
	header(p string) (io.ReaderAt, error) // the program's content
}

// checkWindows is the B1 rule for program p.
func checkWindows(fsys winFS, p string) error {
	if err := winPathForm(p); err != nil {
		return err
	}
	fp, err := fsys.finalPath(p)
	if err != nil {
		return &PathError{p, "final path: " + err.Error()}
	}
	fp, ok := strings.CutPrefix(fp, `\\?\`)
	if !ok || !strings.EqualFold(fp, p) {
		return &PathError{p, "is not its own final path " + strconv.Quote(fp) + " (a short name, a link or a junction)"}
	}
	if t := fsys.driveType(p[:3]); t != driveFixed {
		return &PathError{p, fmt.Sprintf("not on a fixed drive (drive type %d)", t)}
	}
	o, err := fsys.object(p)
	if err != nil {
		return &PathError{p, err.Error()}
	}
	switch {
	case o.Attrs&fileAttrReparse != 0:
		return &PathError{p, "is a reparse point (link)"}
	case o.Attrs&fileAttrDirectory != 0:
		return &PathError{p, "is a folder"}
	}
	if err := checkACL(p, o, badFile); err != nil {
		return err
	}
	r, err := fsys.header(p)
	if err != nil {
		return &PathError{p, err.Error()}
	}
	if err := checkPE(r); err != nil {
		return &PathError{p, err.Error()}
	}
	// Files beside the program that change what it loads (an external
	// manifest, a .NET config): if one exists, only the trusted SIDs may
	// change it. A DotLocal folder redirects DLL loading to files the
	// rule cannot vouch for one by one, so any is refused. (The folder
	// rule already stops new ones.)
	for _, sib := range winSiblings(p) {
		o, err := fsys.object(sib)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return &PathError{sib, err.Error()}
		}
		switch {
		case strings.HasSuffix(sib, ".local"):
			return &PathError{sib, "a DotLocal folder or file redirects what the program loads"}
		case o.Attrs&fileAttrReparse != 0:
			return &PathError{sib, "is a reparse point (link)"}
		}
		if err := checkACL(sib, o, badFile|fileDeleteChild); err != nil {
			return err
		}
	}
	return checkWinFolders(fsys, winDir(p))
}

// checkWinFolder is the rule for a folder that programs are to be put in.
func checkWinFolder(fsys winFS, p string) error {
	if err := winDirForm(p); err != nil {
		return err
	}
	fp, err := fsys.finalPath(p)
	if err != nil {
		return &PathError{p, "final path: " + err.Error()}
	}
	fp, ok := strings.CutPrefix(fp, `\\?\`)
	if !ok || !strings.EqualFold(fp, p) {
		return &PathError{p, "is not its own final path " + strconv.Quote(fp) + " (a short name, a link or a junction)"}
	}
	if t := fsys.driveType(p[:3]); t != driveFixed {
		return &PathError{p, fmt.Sprintf("not on a fixed drive (drive type %d)", t)}
	}
	if err := checkWinFolders(fsys, p); err != nil {
		return err
	}
	// More than for a program that is there already: with the first two an
	// empty folder can be made a junction, and what new files inherit counts.
	o, err := fsys.object(p)
	if err != nil {
		return &PathError{p, err.Error()}
	}
	if err := checkACL(p, o, badExeDir|fileWriteEA|fileWriteAttributes); err != nil {
		return err
	}
	return checkInherited(p, o, badFile|badExeDir)
}

// checkInherited refuses an entry of o that gives an untrusted SID a right in
// bad on what is made in the folder p. CREATOR OWNER and GROUP are whoever
// makes it.
func checkInherited(p string, o winObject, bad uint32) error {
	for _, a := range o.DACL {
		if a.Flags&(aceObjectInherit|aceContainerInherit) == 0 || a.SID == sidCreatorOwner || a.SID == sidCreatorGroup {
			continue
		}
		a.Flags &^= aceInheritOnly
		in := winObject{Owner: o.Owner, DACL: []winACE{a}}
		if err := checkACL(p, in, bad); err != nil {
			var pe *PathError
			if errors.As(err, &pe) {
				pe.Reason = "gives rights to what is put in it: " + pe.Reason
			}
			return err
		}
	}
	return nil
}

// builtinAdmin reports whether sid is the built-in Administrator of a
// computer or domain, or a domain's administrators.
func builtinAdmin(sid string) bool {
	return strings.HasPrefix(sid, "S-1-5-21-") && (strings.HasSuffix(sid, "-500") || strings.HasSuffix(sid, "-512"))
}

// checkMenuFolder is the rule for the common Start menu, dir, where an
// administrator's program writes a shortcut that nothing trusts later. below
// is the folder that need not be looked at any more, with those above it.
// Windows itself and others give accounts rights to delete there, and
// administrators' accounts more; admin says which those are.
func checkMenuFolder(fsys winFS, dir, below string, admin func(sid string) bool) error {
	if err := winDirForm(dir); err != nil {
		return err
	}
	o, err := fsys.object(dir)
	if err != nil {
		return &PathError{dir, err.Error()}
	}
	o.DACL = slices.DeleteFunc(slices.Clone(o.DACL), func(a winACE) bool { return admin(a.SID) })
	if err := checkACL(dir, o, badExeDir&^(fileDeleteChild|rightDelete)|fileWriteAttributes); err != nil {
		return err
	}
	// The shortcut inherits from the folder. Deleting it is no harm either.
	if err := checkInherited(dir, o, badFile&^rightDelete); err != nil {
		return err
	}
	for d := dir; len(d) > 3 && !strings.EqualFold(d, below); d = winDir(d) {
		o, err := fsys.object(d)
		if err != nil {
			return &PathError{d, err.Error()}
		}
		switch {
		case o.Attrs&fileAttrReparse != 0:
			return &PathError{d, "is a reparse point (link or junction)"}
		case o.Attrs&fileAttrDirectory == 0:
			return &PathError{d, "not a folder"}
		}
	}
	return nil
}

// checkWinFolders checks the program's folder dir and every folder above it.
func checkWinFolders(fsys winFS, dir string) error {
	bad := uint32(badExeDir)
	for ; ; dir = winDir(dir) {
		if len(dir) == 3 {
			// The drive root cannot be renamed, so DELETE there does
			// not matter; when it is the program's own folder, the
			// folder rule applies too.
			if bad == badExeDir {
				bad = badExeDir | badRoot
			} else {
				bad = badRoot
			}
		}
		o, err := fsys.object(dir)
		if err != nil {
			return &PathError{dir, err.Error()}
		}
		switch {
		case o.Attrs&fileAttrReparse != 0:
			return &PathError{dir, "is a reparse point (link or junction)"}
		case o.Attrs&fileAttrDirectory == 0:
			return &PathError{dir, "not a folder"}
		}
		if err := checkACL(dir, o, bad); err != nil {
			return err
		}
		if len(dir) == 3 {
			return nil
		}
		bad = badAncestor
	}
}

// winSiblings are the names beside program p that Windows reads when
// it loads p: its external manifest, its .NET config file and its
// DotLocal folder.
func winSiblings(p string) []string { return []string{p + ".manifest", p + ".config", p + ".local"} }

// winDir is the folder of p: `C:\a\b` gives `C:\a`, `C:\a` gives `C:\`.
func winDir(p string) string {
	i := strings.LastIndexByte(p, '\\')
	if i <= 2 {
		return p[:3]
	}
	return p[:i]
}

// winPathForm is section 8.1 item 1 on the text of the path: `X:\...`,
// backslashes only, no device, UNC or stream forms, no empty, "." or
// ".." component, none ending in a dot or space (Windows drops those, so
// two names would open one file), and a .exe name.
func winPathForm(p string) error {
	if err := winDirForm(p); err != nil {
		return err
	}
	if !strings.EqualFold(p[len(p)-4:], ".exe") {
		return &PathError{p, "not a .exe file"}
	}
	return nil
}

// winDirForm is winPathForm for a folder.
func winDirForm(p string) error {
	bad := func(why string) error { return &PathError{p, why} }
	if len(p) < 4 || !(p[0] >= 'A' && p[0] <= 'Z' || p[0] >= 'a' && p[0] <= 'z') || p[1] != ':' || p[2] != '\\' {
		return bad(`not an absolute X:\ path`)
	}
	if strings.ContainsAny(p, "/\x00*?\"<>|") || strings.IndexByte(p[2:], ':') >= 0 {
		return bad("has a character Windows paths cannot hold here (a stream or device name?)")
	}
	for _, c := range strings.Split(p[3:], `\`) {
		switch {
		case c == "", c == ".", c == "..":
			return bad("has an empty, . or .. component")
		case strings.HasSuffix(c, ".") || strings.HasSuffix(c, " "):
			return bad("has a component ending in a dot or a space")
		}
		for _, r := range c {
			if r < 0x20 {
				return bad("has a control character")
			}
		}
	}
	return nil
}

// mapGeneric maps generic rights to file rights (MapGenericMask with the
// file generic mapping).
func mapGeneric(m uint32) uint32 {
	if m&genericRead != 0 {
		m |= fileGenericRead
	}
	if m&genericWrite != 0 {
		m |= fileGenericWrite
	}
	if m&genericExecute != 0 {
		m |= fileGenericExecute
	}
	if m&genericAll != 0 {
		m |= fileAllAccess
	}
	return m &^ (genericRead | genericWrite | genericExecute | genericAll)
}

var rightNames = []struct {
	bit  uint32
	name string
}{
	{fileWriteData, "write (add file)"}, {fileAppendData, "append (add folder)"}, {fileWriteEA, "write extended attributes"},
	{fileDeleteChild, "delete child"}, {fileWriteAttributes, "write attributes"}, {rightDelete, "delete"},
	{rightWriteDAC, "change permissions"}, {rightWriteOwner, "take ownership"},
}

// checkACL refuses an untrusted owner, a NULL DACL, and an allow entry
// that grants an untrusted SID any right in bad. Deny entries are
// ignored (conservative); inherit-only entries do not apply to this
// object and are skipped (so CREATOR OWNER and GROUP on them pass); an
// entry of a type the rule does not know is refused.
func checkACL(p string, o winObject, bad uint32) error {
	if !trustedSIDs[o.Owner] {
		return &PathError{p, "owned by " + sidName(o.Owner)}
	}
	if o.NullDACL {
		return &PathError{p, "has no access list (everyone has full access)"}
	}
	for _, a := range o.DACL {
		switch a.Type {
		case aceDenied, aceDeniedObject, aceDeniedCallback, aceDeniedCallbackObject:
			continue
		case aceAllowed, aceAllowedObject, aceAllowedCallback, aceAllowedCallbackObject:
		default:
			return &PathError{p, fmt.Sprintf("has an access entry of unknown type %d", a.Type)}
		}
		if a.Flags&aceInheritOnly != 0 || trustedSIDs[a.SID] {
			continue
		}
		if m := mapGeneric(a.Mask) & bad; m != 0 {
			var names []string
			for _, r := range rightNames {
				if m&r.bit != 0 {
					names = append(names, r.name)
				}
			}
			return &PathError{p, sidName(a.SID) + " may " + strings.Join(names, ", ")}
		}
	}
	return nil
}

// checkPE requires an MZ header pointing at a "PE\0\0" signature (SR0
// I2), so a script or shortcut renamed to .exe never reaches a handler.
func checkPE(r io.ReaderAt) error {
	var b [64]byte
	if _, err := r.ReadAt(b[:], 0); err != nil || b[0] != 'M' || b[1] != 'Z' {
		return errors.New("not a Windows program (no MZ header)")
	}
	off := binary.LittleEndian.Uint32(b[0x3C:])
	var sig [4]byte
	if off < 64 || off > 1<<20 {
		return errors.New("not a Windows program (bad PE offset)")
	}
	if _, err := r.ReadAt(sig[:], int64(off)); err != nil || string(sig[:]) != "PE\x00\x00" {
		return errors.New("not a Windows program (no PE signature)")
	}
	return nil
}

// parseSD reads a self-relative security descriptor (owner and DACL).
// Every offset and size is bounds-checked: the bytes come from the
// system, but a parser this close to the boundary must not panic.
func parseSD(b []byte) (winObject, error) {
	var o winObject
	bad := errors.New("malformed security descriptor")
	if len(b) < 20 || b[0] != 1 {
		return o, bad
	}
	control := binary.LittleEndian.Uint16(b[2:])
	if control&0x8000 == 0 { // SE_SELF_RELATIVE
		return o, bad
	}
	ownerOff := binary.LittleEndian.Uint32(b[4:])
	daclOff := binary.LittleEndian.Uint32(b[16:])
	if ownerOff != 0 {
		s, _, err := parseSID(b, ownerOff)
		if err != nil {
			return o, err
		}
		o.Owner = s
	}
	if control&0x0004 == 0 || daclOff == 0 { // SE_DACL_PRESENT
		o.NullDACL = true
		return o, nil
	}
	if uint64(daclOff)+8 > uint64(len(b)) {
		return o, bad
	}
	acl := b[daclOff:]
	size := int(binary.LittleEndian.Uint16(acl[2:]))
	count := int(binary.LittleEndian.Uint16(acl[4:]))
	if size < 8 || size > len(acl) {
		return o, bad
	}
	acl = acl[:size]
	pos := 8
	for i := 0; i < count; i++ {
		if pos+8 > len(acl) {
			return o, bad
		}
		t, flags := acl[pos], acl[pos+1]
		n := int(binary.LittleEndian.Uint16(acl[pos+2:]))
		if n < 8 || pos+n > len(acl) {
			return o, bad
		}
		ace := acl[pos : pos+n]
		a := winACE{Type: t, Flags: flags, Mask: binary.LittleEndian.Uint32(ace[4:])}
		sidAt := uint32(8)
		switch t {
		case aceAllowedObject, aceDeniedObject, aceAllowedCallbackObject, aceDeniedCallbackObject:
			if len(ace) < 12 {
				return o, bad
			}
			of := binary.LittleEndian.Uint32(ace[8:])
			sidAt = 12
			if of&1 != 0 {
				sidAt += 16
			}
			if of&2 != 0 {
				sidAt += 16
			}
		}
		switch t {
		case aceAllowed, aceDenied, aceAllowedObject, aceDeniedObject,
			aceAllowedCallback, aceDeniedCallback, aceAllowedCallbackObject, aceDeniedCallbackObject:
			s, _, err := parseSID(ace, sidAt)
			if err != nil {
				return o, err
			}
			a.SID = s
		}
		o.DACL = append(o.DACL, a)
		pos += n
	}
	return o, nil
}

// parseSID reads a binary SID at off and returns its S-1-... form and
// length.
func parseSID(b []byte, off uint32) (string, int, error) {
	bad := errors.New("malformed SID")
	if uint64(off)+8 > uint64(len(b)) {
		return "", 0, bad
	}
	s := b[off:]
	n := int(s[1])
	if s[0] != 1 || n > 15 || 8+4*n > len(s) {
		return "", 0, bad
	}
	var auth uint64
	for _, c := range s[2:8] {
		auth = auth<<8 | uint64(c)
	}
	var sb strings.Builder
	sb.WriteString("S-1-")
	if auth >= 1<<32 {
		fmt.Fprintf(&sb, "0x%012X", auth)
	} else {
		sb.WriteString(strconv.FormatUint(auth, 10))
	}
	for i := 0; i < n; i++ {
		sb.WriteByte('-')
		sb.WriteString(strconv.FormatUint(uint64(binary.LittleEndian.Uint32(s[8+4*i:])), 10))
	}
	return sb.String(), 8 + 4*n, nil
}

// pipePrefix and validPipeName are the only pipe name form the helper
// opens (SR0 I3): a local pipe, never a UNC path (which would make the
// elevated helper authenticate to another host) or a file.
const pipePrefix = `\\.\pipe\radlib-elevate-`

func validPipeName(s string) bool {
	h, ok := strings.CutPrefix(s, pipePrefix)
	if !ok || len(h) != 32 {
		return false
	}
	for i := 0; i < len(h); i++ {
		if !(h[i] >= '0' && h[i] <= '9' || h[i] >= 'a' && h[i] <= 'f') {
			return false
		}
	}
	return true
}

// channelArg is the helper's channel argument, "<pipe name>,<SID>": the
// name and the owner of both pipes, the caller's user. The name is no
// secret, and once the caller has gone anyone may make a pipe of that
// name, so the helper serves nobody but that owner. An ordinary account
// cannot make a pipe that another account owns. It is one argument so
// that a helper from before the check refuses the name, and a new one
// refuses an argument without an owner.
func channelArg(pipe, owner string) string { return pipe + "," + owner }

// parseChannelArg takes channelArg apart and accepts no other form.
func parseChannelArg(s string) (pipe, owner string, err error) {
	pipe, owner, ok := strings.Cut(s, ",")
	switch {
	case !validPipeName(pipe):
		return "", "", errors.New("elevate: the helper's channel argument is not a radlib-elevate pipe name")
	case !ok:
		return "", "", errors.New("elevate: the helper's channel argument names no pipe owner (the app that started it uses an older radgo)")
	case !validSID(owner):
		return "", "", errors.New("elevate: the pipe owner in the helper's channel argument is not a SID")
	}
	return pipe, owner, nil
}

// validSID reports whether s is a SID in the one spelling that Windows
// and parseSID give it. An authority of 2^32 or more, which they write in
// hex, is refused: no account has one.
func validSID(s string) bool {
	s, ok := strings.CutPrefix(s, "S-1-")
	parts := strings.Split(s, "-")
	if !ok || len(parts) < 2 || len(parts) > 16 { // the authority and up to 15 more
		return false
	}
	for _, p := range parts {
		if n, err := strconv.ParseUint(p, 10, 32); err != nil || strconv.FormatUint(n, 10) != p {
			return false
		}
	}
	return true
}

// checkPipeOwner refuses a pipe whose security descriptor sd names
// another owner than the SID owner, or none, or cannot be read.
func checkPipeOwner(sd []byte, owner string) error {
	o, err := parseSD(sd)
	if err != nil {
		return fmt.Errorf("elevate: the channel's owner: %w", err)
	}
	if o.Owner == "" || o.Owner != owner {
		return fmt.Errorf("elevate: the channel belongs to %s, not to the caller %s", sidName(o.Owner), sidName(owner))
	}
	return nil
}
