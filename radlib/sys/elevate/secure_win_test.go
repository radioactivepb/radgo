package elevate

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

// SIDs and masks seen on a default Windows 11 install.
const (
	sidSystem   = "S-1-5-18"
	sidAdmins   = "S-1-5-32-544"
	sidTI       = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
	sidUsers    = "S-1-5-32-545"
	sidAuth     = "S-1-5-11"
	sidEveryone = "S-1-1-0"
	sidCreator  = "S-1-3-0"
	sidPackages = "S-1-15-2-1"
	sidUser     = "S-1-5-21-1004336348-1177238915-682003330-1001"

	maskRX     = 0x001200A9
	maskModify = 0x001301BF
	maskFull   = 0x001F01FF

	flagsInherited = 0x10
	flagsIOCIOI    = 0x0B // object inherit, container inherit, inherit only
)

func allow(sid string, mask uint32) winACE { return winACE{Type: aceAllowed, Mask: mask, SID: sid} }

type fakeWin struct {
	objs   map[string]winObject
	final  map[string]string
	drive  uint32
	pe     []byte
	readOK bool
}

func (f *fakeWin) driveType(root string) uint32 { return f.drive }
func (f *fakeWin) finalPath(p string) (string, error) {
	if fp, ok := f.final[p]; ok {
		return fp, nil
	}
	return `\\?\` + p, nil
}
func (f *fakeWin) object(p string) (winObject, error) {
	o, ok := f.objs[p]
	if !ok {
		return o, fmt.Errorf("not found: %w", fs.ErrNotExist)
	}
	return o, nil
}
func (f *fakeWin) header(p string) (io.ReaderAt, error) { return bytes.NewReader(f.pe), nil }

// peFile is a minimal MZ/PE header.
func peFile() []byte {
	b := make([]byte, 0x84)
	b[0], b[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(b[0x3C:], 0x80)
	copy(b[0x80:], "PE\x00\x00")
	return b
}

// stdWindows is a default install: the drive root, Windows, System32 and
// whoami.exe, Program Files with an admin-installed Pad, and the folders
// a user can write.
func stdWindows() *fakeWin {
	dir := func(owner string, aces ...winACE) winObject {
		return winObject{Owner: owner, DACL: aces, Attrs: fileAttrDirectory}
	}
	file := func(owner string, aces ...winACE) winObject {
		return winObject{Owner: owner, DACL: aces, Attrs: 0x20}
	}
	inh := func(a winACE) winACE { a.Flags = flagsInherited; return a }
	io := func(a winACE) winACE { a.Flags = flagsIOCIOI; return a }
	sysDir := []winACE{allow(sidTI, maskFull), allow(sidSystem, maskModify), allow(sidAdmins, maskModify),
		allow(sidUsers, maskRX), io(allow(sidCreator, genericAll)), io(allow(sidSystem, genericAll)),
		allow(sidPackages, maskRX)}
	pf := append([]winACE{}, sysDir...)
	inPF := []winACE{inh(allow(sidSystem, maskFull)), inh(allow(sidAdmins, maskFull)), inh(allow(sidUsers, maskRX)),
		inh(allow(sidPackages, maskRX)), io(allow(sidCreator, genericAll))}
	userDir := []winACE{inh(allow(sidSystem, maskFull)), inh(allow(sidAdmins, maskFull)), inh(allow(sidUser, maskFull))}
	toolsDir := []winACE{inh(allow(sidAdmins, maskFull)), inh(allow(sidSystem, maskFull)), inh(allow(sidUsers, maskRX)),
		inh(allow(sidAuth, maskModify))}
	return &fakeWin{
		drive: driveFixed,
		pe:    peFile(),
		objs: map[string]winObject{
			`C:\`: dir(sidTI, allow(sidAdmins, maskFull), allow(sidSystem, maskFull), allow(sidUsers, maskRX),
				allow(sidAuth, fileAppendData), io(allow(sidAuth, maskModify)), io(allow(sidCreator, genericAll))),
			`C:\Windows`:                                      dir(sidTI, sysDir...),
			`C:\Windows\System32`:                             dir(sidTI, sysDir...),
			`C:\Windows\System32\whoami.exe`:                  file(sidTI, allow(sidTI, maskFull), allow(sidAdmins, maskRX), allow(sidSystem, maskRX), allow(sidUsers, maskRX), allow(sidPackages, maskRX)),
			`C:\Program Files`:                                dir(sidTI, pf...),
			`C:\Program Files\Pad`:                            dir(sidAdmins, inPF...),
			`C:\Program Files\Pad\pad.exe`:                    file(sidAdmins, inPF[:4]...),
			`C:\Users`:                                        dir(sidSystem, allow(sidSystem, maskFull), allow(sidAdmins, maskFull), allow(sidUsers, maskRX), allow(sidEveryone, maskRX)),
			`C:\Users\pat`:                                    dir(sidSystem, allow(sidSystem, maskFull), allow(sidAdmins, maskFull), allow(sidUser, maskFull)),
			`C:\Users\pat\AppData`:                            dir(sidUser, userDir...),
			`C:\Users\pat\AppData\Local`:                      dir(sidUser, userDir...),
			`C:\Users\pat\AppData\Local\Temp`:                 dir(sidUser, userDir...),
			`C:\Users\pat\AppData\Local\Temp\pad.exe`:         file(sidUser, userDir...),
			`C:\Users\pat\AppData\Local\Programs`:             dir(sidUser, userDir...),
			`C:\Users\pat\AppData\Local\Programs\Pad`:         dir(sidUser, userDir...),
			`C:\Users\pat\AppData\Local\Programs\Pad\pad.exe`: file(sidUser, userDir...),

			`C:\Tools`:       dir(sidAdmins, toolsDir...),
			`C:\Tools\x.exe`: file(sidAdmins, toolsDir...),
		},
	}
}

func TestCheckWindowsPasses(t *testing.T) {
	for _, p := range []string{`C:\Windows\System32\whoami.exe`, `C:\Program Files\Pad\pad.exe`, `c:\program files\pad\PAD.EXE`} {
		f := stdWindows()
		if strings.HasPrefix(p, "c:") {
			// The caller's spelling differs only in case from the final path.
			f.final = map[string]string{p: `\\?\C:\Program Files\Pad\pad.exe`}
			for k, v := range f.objs {
				f.objs[strings.ToLower(k)] = v
			}
			f.objs[`c:\program files\pad\PAD.EXE`] = f.objs[`C:\Program Files\Pad\pad.exe`]
		}
		if err := checkWindows(f, p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestCheckWindowsRefuses(t *testing.T) {
	type tc struct {
		path   string
		change func(f *fakeWin)
		reason string
	}
	pad := `C:\Program Files\Pad\pad.exe`
	setFile := func(fn func(o *winObject)) func(f *fakeWin) {
		return func(f *fakeWin) { o := f.objs[pad]; fn(&o); f.objs[pad] = o }
	}
	setDir := func(d string, fn func(o *winObject)) func(f *fakeWin) {
		return func(f *fakeWin) { o := f.objs[d]; fn(&o); f.objs[d] = o }
	}
	add := func(a winACE) func(o *winObject) {
		return func(o *winObject) { o.DACL = append(append([]winACE{}, o.DACL...), a) }
	}
	cases := map[string]tc{
		"temp":               {path: `C:\Users\pat\AppData\Local\Temp\pad.exe`, reason: "owned by S-1-5-21"},
		"per-user programs":  {path: `C:\Users\pat\AppData\Local\Programs\Pad\pad.exe`, reason: "owned by S-1-5-21"},
		"C:\\Tools inherits": {path: `C:\Tools\x.exe`, reason: "Authenticated Users may write"},
		"ISO mount":          {path: pad, change: func(f *fakeWin) { f.drive = 5 }, reason: "not on a fixed drive"},
		"network drive":      {path: pad, change: func(f *fakeWin) { f.drive = 4 }, reason: "not on a fixed drive"},
		"UNC":                {path: `\\host\share\pad.exe`, reason: "absolute"},
		"device path":        {path: `\\?\C:\Program Files\Pad\pad.exe`, reason: "absolute"},
		"dot device":         {path: `\\.\C:\pad.exe`, reason: "absolute"},
		"stream":             {path: `C:\Program Files\Pad\pad.exe:evil.exe`, reason: "stream"},
		"slash":              {path: `C:/Program Files/Pad/pad.exe`, reason: "absolute"},
		"mixed slash":        {path: `C:\Program Files/Pad\pad.exe`, reason: "stream"},
		"relative":           {path: `pad.exe`, reason: "absolute"},
		"drive relative":     {path: `C:pad.exe`, reason: "absolute"},
		"dotdot":             {path: `C:\Program Files\Pad\..\Pad\pad.exe`, reason: ". or .."},
		"empty component":    {path: `C:\Program Files\\Pad\pad.exe`, reason: "empty"},
		"trailing dot":       {path: `C:\Program Files\Pad.\pad.exe`, reason: "dot or a space"},
		"trailing space":     {path: `C:\Program Files\Pad \pad.exe`, reason: "dot or a space"},
		"not exe":            {path: `C:\Program Files\Pad\pad.bat`, reason: ".exe"},
		"short name": {path: `C:\PROGRA~1\Pad\pad.exe`, change: func(f *fakeWin) {
			f.final = map[string]string{`C:\PROGRA~1\Pad\pad.exe`: `\\?\C:\Program Files\Pad\pad.exe`}
		}, reason: "final path"},
		"junction above":       {path: pad, change: func(f *fakeWin) { f.final = map[string]string{pad: `\\?\D:\Elsewhere\pad.exe`} }, reason: "final path"},
		"final path is UNC":    {path: pad, change: func(f *fakeWin) { f.final = map[string]string{pad: `\\?\UNC\host\share\pad.exe`} }, reason: "final path"},
		"final path no prefix": {path: pad, change: func(f *fakeWin) { f.final = map[string]string{pad: pad} }, reason: "final path"},
		"file is reparse":      {path: pad, change: setFile(func(o *winObject) { o.Attrs |= fileAttrReparse }), reason: "reparse"},
		"file is folder":       {path: pad, change: setFile(func(o *winObject) { o.Attrs = fileAttrDirectory }), reason: "is a folder"},
		"folder is reparse":    {path: pad, change: setDir(`C:\Program Files`, func(o *winObject) { o.Attrs |= fileAttrReparse }), reason: "reparse"},
		"folder is a file":     {path: pad, change: setDir(`C:\Program Files\Pad`, func(o *winObject) { o.Attrs = 0x20 }), reason: "not a folder"},
		"file user owner":      {path: pad, change: setFile(func(o *winObject) { o.Owner = sidUser }), reason: "owned by"},
		"file no owner":        {path: pad, change: setFile(func(o *winObject) { o.Owner = "" }), reason: "no owner"},
		"root user owner":      {path: pad, change: setDir(`C:\`, func(o *winObject) { o.Owner = sidUser }), reason: "owned by"},
		"null DACL":            {path: pad, change: setFile(func(o *winObject) { o.NullDACL = true }), reason: "no access list"},
		"unknown ACE":          {path: pad, change: setFile(add(winACE{Type: 0x11, Mask: 1, SID: sidUsers})), reason: "unknown type"},
		"file write":           {path: pad, change: setFile(add(allow(sidUsers, fileWriteData))), reason: "Users may write"},
		"file append":          {path: pad, change: setFile(add(allow(sidUsers, fileAppendData))), reason: "append"},
		"file write EA":        {path: pad, change: setFile(add(allow(sidUsers, fileWriteEA))), reason: "extended"},
		"file write attrs":     {path: pad, change: setFile(add(allow(sidUsers, fileWriteAttributes))), reason: "write attributes"},
		"file delete":          {path: pad, change: setFile(add(allow(sidUsers, rightDelete))), reason: "delete"},
		"file WRITE_DAC":       {path: pad, change: setFile(add(allow(sidUser, rightWriteDAC))), reason: "permissions"},
		"file WRITE_OWNER":     {path: pad, change: setFile(add(allow(sidUser, rightWriteOwner))), reason: "ownership"},
		"file GENERIC_WRITE":   {path: pad, change: setFile(add(allow(sidEveryone, genericWrite))), reason: "Everyone may write"},
		"file GENERIC_ALL":     {path: pad, change: setFile(add(allow(sidAuth, genericAll))), reason: "Authenticated Users"},
		"deny does not help": {path: pad, change: setFile(func(o *winObject) {
			o.DACL = append([]winACE{{Type: aceDenied, Mask: maskFull, SID: sidUsers}}, append(o.DACL, allow(sidUsers, fileWriteData))...)
		}), reason: "Users may write"},
		"callback allow":        {path: pad, change: setFile(add(winACE{Type: aceAllowedCallback, Mask: fileWriteData, SID: sidUsers})), reason: "Users may write"},
		"object allow":          {path: pad, change: setFile(add(winACE{Type: aceAllowedObject, Mask: rightDelete, SID: sidUsers})), reason: "delete"},
		"effective CREATOR":     {path: pad, change: setFile(add(allow(sidCreator, genericAll))), reason: "CREATOR OWNER"},
		"OWNER RIGHTS":          {path: pad, change: setFile(add(allow("S-1-3-4", rightWriteDAC))), reason: "OWNER RIGHTS"},
		"exe dir add file":      {path: pad, change: setDir(`C:\Program Files\Pad`, add(allow(sidUsers, fileWriteData))), reason: "add file"},
		"exe dir add folder":    {path: pad, change: setDir(`C:\Program Files\Pad`, add(allow(sidUsers, fileAppendData))), reason: "add folder"},
		"exe dir delete child":  {path: pad, change: setDir(`C:\Program Files\Pad`, add(allow(sidUsers, fileDeleteChild))), reason: "delete child"},
		"exe dir delete":        {path: pad, change: setDir(`C:\Program Files\Pad`, add(allow(sidUsers, rightDelete))), reason: "delete"},
		"ancestor delete child": {path: pad, change: setDir(`C:\Program Files`, add(allow(sidUsers, fileDeleteChild))), reason: "delete child"},
		"ancestor delete":       {path: pad, change: setDir(`C:\Program Files`, add(allow(sidUsers, rightDelete))), reason: "delete"},
		"ancestor WRITE_DAC":    {path: pad, change: setDir(`C:\Program Files`, add(allow(sidUsers, rightWriteDAC))), reason: "permissions"},
		"root delete child":     {path: pad, change: setDir(`C:\`, add(allow(sidAuth, fileDeleteChild))), reason: "delete child"},
		"root WRITE_OWNER":      {path: pad, change: setDir(`C:\`, add(allow(sidAuth, rightWriteOwner))), reason: "ownership"},
		"not PE": {path: pad, change: func(f *fakeWin) {
			f.pe = []byte("@echo off\r\nrem a batch file renamed to .exe\r\n" + strings.Repeat(" ", 64))
		}, reason: "MZ"},
		"MZ without PE": {path: pad, change: func(f *fakeWin) { f.pe = peFile()[:0x80] }, reason: "PE signature"},
		"bad PE offset": {path: pad, change: func(f *fakeWin) { b := peFile(); binary.LittleEndian.PutUint32(b[0x3C:], 0xFFFFFFF0); f.pe = b }, reason: "PE offset"},
		"short file":    {path: pad, change: func(f *fakeWin) { f.pe = []byte("MZ") }, reason: "MZ"},
		"user manifest": {path: pad, change: func(f *fakeWin) {
			f.objs[pad+".manifest"] = winObject{Owner: sidAdmins, DACL: []winACE{allow(sidUsers, maskModify)}}
		}, reason: "Users may write"},
		"user DotLocal": {path: pad, change: func(f *fakeWin) {
			f.objs[pad+".local"] = winObject{Owner: sidUser, Attrs: fileAttrDirectory}
		}, reason: "DotLocal"},
		"admin DotLocal": {path: pad, change: func(f *fakeWin) {
			f.objs[pad+".local"] = winObject{Owner: sidTI, Attrs: fileAttrDirectory, DACL: []winACE{allow(sidUsers, maskRX)}}
		}, reason: "DotLocal"},
		"user config": {path: pad, change: func(f *fakeWin) {
			f.objs[pad+".config"] = winObject{Owner: sidAdmins, DACL: []winACE{allow(sidAuth, fileWriteData)}}
		}, reason: "Authenticated Users may write"},
		"manifest link": {path: pad, change: func(f *fakeWin) {
			f.objs[pad+".manifest"] = winObject{Owner: sidAdmins, Attrs: fileAttrReparse}
		}, reason: "reparse"},
		"program in the drive root": {path: `C:\pad.exe`, change: func(f *fakeWin) {
			f.objs[`C:\pad.exe`] = f.objs[pad]
		}, reason: "Authenticated Users may append (add folder)"},
		"missing folder": {path: pad, change: func(f *fakeWin) { delete(f.objs, `C:\Program Files`) }, reason: "not found"},
	}
	for name, c := range cases {
		f := stdWindows()
		if c.change != nil {
			c.change(f)
		}
		err := checkWindows(f, c.path)
		var pe *PathError
		if !errors.As(err, &pe) || !errors.Is(err, ErrInsecurePath) {
			t.Errorf("%s: %v, want a PathError", name, err)
			continue
		}
		if !strings.Contains(err.Error(), c.reason) {
			t.Errorf("%s: %v, want %q in it", name, err, c.reason)
		}
	}
}

// What the rule allows on purpose: add-file and add-folder on folders
// above the program's own (they cannot replace a name that exists),
// DELETE on the drive root, inherit-only entries, and deny entries.
func TestCheckWindowsAllowed(t *testing.T) {
	add := func(d string, a winACE) func(f *fakeWin) {
		return func(f *fakeWin) { o := f.objs[d]; o.DACL = append(append([]winACE{}, o.DACL...), a); f.objs[d] = o }
	}
	for name, change := range map[string]func(*fakeWin){
		"ancestor add file":  add(`C:\Program Files`, allow(sidUsers, fileWriteData|fileAppendData)),
		"root add folder":    add(`C:\`, allow(sidEveryone, fileAppendData|fileWriteData)),
		"root delete":        add(`C:\`, allow(sidUsers, rightDelete)),
		"inherit-only write": add(`C:\Program Files\Pad`, winACE{Type: aceAllowed, Flags: flagsIOCIOI, Mask: genericAll, SID: sidUsers}),
		"deny":               add(`C:\Program Files\Pad\pad.exe`, winACE{Type: aceDenied, Mask: maskFull, SID: sidUsers}),
		"admin manifest": func(f *fakeWin) {
			f.objs[`C:\Program Files\Pad\pad.exe.manifest`] = winObject{Owner: sidAdmins, DACL: []winACE{allow(sidUsers, maskRX)}}
		},
		"user read and execute": add(`C:\Program Files\Pad\pad.exe`, allow(sidUser, maskRX|genericRead|genericExecute)),
	} {
		f := stdWindows()
		change(f)
		if err := checkWindows(f, `C:\Program Files\Pad\pad.exe`); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestMapGeneric(t *testing.T) {
	for in, want := range map[uint32]uint32{
		genericRead:               fileGenericRead,
		genericWrite:              fileGenericWrite,
		genericExecute:            fileGenericExecute,
		genericAll:                fileAllAccess,
		genericRead | 0x40:        fileGenericRead | 0x40,
		rightDelete:               rightDelete,
		genericWrite | genericAll: fileAllAccess,
	} {
		if got := mapGeneric(in); got != want {
			t.Errorf("mapGeneric(%#x) = %#x, want %#x", in, got, want)
		}
	}
}

// encodeSID and encodeSD build the binary forms parseSD reads.
func encodeSID(s string) []byte {
	parts := strings.Split(s, "-")[2:]
	var auth uint64
	for _, c := range parts[0] {
		auth = auth*10 + uint64(c-'0')
	}
	b := []byte{1, byte(len(parts) - 1), 0, 0, 0, 0, 0, 0}
	for i := 0; i < 6; i++ {
		b[2+i] = byte(auth >> (8 * (5 - i)))
	}
	for _, p := range parts[1:] {
		var v uint64
		for _, c := range p {
			v = v*10 + uint64(c-'0')
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(v))
	}
	return b
}

func encodeSD(owner string, dacl []winACE, present bool) []byte {
	b := make([]byte, 20)
	b[0] = 1
	control := uint16(0x8000)
	if present {
		control |= 0x0004
	}
	binary.LittleEndian.PutUint16(b[2:], control)
	if owner != "" {
		binary.LittleEndian.PutUint32(b[4:], uint32(len(b)))
		b = append(b, encodeSID(owner)...)
	}
	if present {
		binary.LittleEndian.PutUint32(b[16:], uint32(len(b)))
		var aces []byte
		for _, a := range dacl {
			sid := encodeSID(a.SID)
			ace := []byte{a.Type, a.Flags, 0, 0}
			ace = binary.LittleEndian.AppendUint32(ace, a.Mask)
			if a.Type == aceAllowedObject {
				ace = binary.LittleEndian.AppendUint32(ace, 1) // ObjectType present
				ace = append(ace, make([]byte, 16)...)
			}
			ace = append(ace, sid...)
			binary.LittleEndian.PutUint16(ace[2:], uint16(len(ace)))
			aces = append(aces, ace...)
		}
		hdr := []byte{2, 0, 0, 0, 0, 0, 0, 0}
		binary.LittleEndian.PutUint16(hdr[2:], uint16(8+len(aces)))
		binary.LittleEndian.PutUint16(hdr[4:], uint16(len(dacl)))
		b = append(append(b, hdr...), aces...)
	}
	return b
}

func TestParseSD(t *testing.T) {
	dacl := []winACE{allow(sidTI, maskFull), {Type: aceDenied, Mask: 1, SID: sidUsers},
		{Type: aceAllowed, Flags: flagsIOCIOI, Mask: genericAll, SID: sidCreator},
		{Type: aceAllowedObject, Mask: rightDelete, SID: sidUser}, allow(sidPackages, maskRX)}
	o, err := parseSD(encodeSD(sidAdmins, dacl, true))
	if err != nil {
		t.Fatal(err)
	}
	if o.Owner != sidAdmins || o.NullDACL || len(o.DACL) != len(dacl) {
		t.Fatalf("parseSD = %+v", o)
	}
	for i, a := range dacl {
		if o.DACL[i] != a {
			t.Errorf("ACE %d = %+v, want %+v", i, o.DACL[i], a)
		}
	}
	o, err = parseSD(encodeSD(sidAdmins, nil, false))
	if err != nil || !o.NullDACL {
		t.Errorf("no DACL: %+v %v", o, err)
	}
	o, err = parseSD(encodeSD("", []winACE{}, true))
	if err != nil || o.Owner != "" || o.NullDACL {
		t.Errorf("no owner, empty DACL: %+v %v", o, err)
	}
	// A large authority prints in hex, as Windows does.
	if s, _, err := parseSID([]byte{1, 0, 1, 2, 3, 4, 5, 6}, 0); err != nil || s != "S-1-0x010203040506" {
		t.Errorf("parseSID = %q %v", s, err)
	}
	good := encodeSD(sidAdmins, dacl, true)
	for name, b := range map[string][]byte{
		"short":        good[:10],
		"not relative": func() []byte { c := bytes.Clone(good); c[3] = 0; return c }(),
		"revision":     func() []byte { c := bytes.Clone(good); c[0] = 2; return c }(),
		"owner offset": func() []byte { c := bytes.Clone(good); binary.LittleEndian.PutUint32(c[4:], 1<<30); return c }(),
		"dacl offset": func() []byte {
			c := bytes.Clone(good)
			binary.LittleEndian.PutUint32(c[16:], uint32(len(c))-4)
			return c
		}(),
		"truncated": good[:len(good)-3],
		"ace count": func() []byte {
			c := bytes.Clone(good)
			o := binary.LittleEndian.Uint32(c[16:])
			binary.LittleEndian.PutUint16(c[o+4:], 99)
			return c
		}(),
		"sid subauths": func() []byte { c := encodeSD(sidAdmins, nil, false); c[21] = 15; return c }(),
		"sid revision": func() []byte { c := bytes.Clone(good); c[20] = 2; return c }(),
	} {
		if _, err := parseSD(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func FuzzParseSD(f *testing.F) {
	f.Add(encodeSD(sidAdmins, []winACE{allow(sidTI, maskFull), {Type: aceAllowedObject, Mask: 1, SID: sidUser}}, true))
	f.Add(encodeSD("", nil, false))
	f.Fuzz(func(t *testing.T, b []byte) {
		o, err := parseSD(b)
		if err == nil {
			checkACL(`C:\x.exe`, o, badFile) // must not panic either
		}
	})
}

func TestChannelArg(t *testing.T) {
	const pipe = pipePrefix + "0123456789abcdef0123456789abcdef"
	for _, sid := range []string{
		sidUser, sidSystem, "S-1-5-80-1-2-3-4-5",
		"S-1-12-1-4294967295-0-1-2", // a Microsoft Entra account
		"S-1-5-1-2-3-4-5-6-7-8-9-10-11-12-13-14-15",
	} {
		arg := channelArg(pipe, sid)
		p, o, err := parseChannelArg(arg)
		if err != nil || p != pipe || o != sid {
			t.Errorf("parseChannelArg(%q) = %q, %q, %v", arg, p, o, err)
		}
		if err := checkArgs([]string{arg}); err != nil { // the rules of Options.Args
			t.Errorf("%q: %v", arg, err)
		}
		// A helper from before the owner check takes a bare name only.
		if validPipeName(arg) {
			t.Errorf("%q passes as a pipe name", arg)
		}
		if s, _, err := parseSID(encodeSID(sid), 0); err != nil || s != sid {
			t.Errorf("parseSID gives %q, %v for %q", s, err, sid)
		}
	}
	for _, arg := range []string{
		"", ",", ",S-1-5-18",
		pipe, // a caller from before the owner check
		pipe + ",",
		pipe + ",,S-1-5-18",
		pipe + ",S-1-5-18,",
		pipe + ",S-1-5-18,S-1-5-19",
		pipe + ", S-1-5-18",
		pipe + ",S-1-5-18 ",
		pipe + ",S-1-5-18\x00",
		pipe + ",s-1-5-18",
		pipe + ",S-2-5-18",
		pipe + ",S-1-5",
		pipe + ",S-1-5-",
		pipe + ",S-1-5--18",
		pipe + ",S-1-5-018",
		pipe + ",S-1-5-+18",
		pipe + ",S-1-0x5-18",
		pipe + ",S-1-5-4294967296",
		pipe + ",S-1-5-1-2-3-4-5-6-7-8-9-10-11-12-13-14-15-16",
		pipe + ",BA",
		pipe + ",no owner",
		`\\host\pipe\radlib-elevate-0123456789abcdef0123456789abcdef,S-1-5-18`,
		pipe + "-r,S-1-5-18",
	} {
		if p, o, err := parseChannelArg(arg); err == nil || p != "" || o != "" {
			t.Errorf("parseChannelArg(%q) = %q, %q, %v", arg, p, o, err)
		}
	}
}

// TestCheckPipeOwner is the helper's decision about whose pipes it
// serves. An administrator who approves a standard user's prompt changes
// nothing here: the owner is the caller's user, whoever the helper runs as.
func TestCheckPipeOwner(t *testing.T) {
	const sidOther = "S-1-5-21-1004336348-1177238915-682003330-1002"
	for _, sd := range [][]byte{encodeSD(sidUser, nil, false), encodeSD(sidUser, []winACE{allow(sidAdmins, genericAll)}, true)} {
		if err := checkPipeOwner(sd, sidUser); err != nil {
			t.Errorf("the caller's pipe: %v", err)
		}
	}
	for name, c := range map[string]struct {
		sd    []byte
		owner string
	}{
		"another user":      {encodeSD(sidOther, nil, false), sidUser},
		"a longer SID":      {encodeSD(sidUser+"-1", nil, false), sidUser},
		"Administrators":    {encodeSD(sidAdmins, nil, false), sidUser},
		"SYSTEM":            {encodeSD(sidSystem, nil, false), sidUser},
		"no owner":          {encodeSD("", nil, false), sidUser},
		"nobody expected":   {encodeSD(sidUser, nil, false), ""},
		"neither":           {encodeSD("", nil, false), ""},
		"no descriptor":     {nil, sidUser},
		"cut short":         {encodeSD(sidUser, nil, false)[:30], sidUser},
		"access list alone": {encodeSD("", []winACE{allow(sidUser, genericAll)}, true), sidUser},
	} {
		if err := checkPipeOwner(c.sd, c.owner); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestValidPipeName(t *testing.T) {
	good := pipePrefix + "0123456789abcdef0123456789abcdef"
	if !validPipeName(good) {
		t.Errorf("%s refused", good)
	}
	for _, s := range []string{
		"",
		pipePrefix + "0123456789ABCDEF0123456789abcdef", // upper case
		pipePrefix + "0123456789abcdef0123456789abcde",  // 31
		pipePrefix + "0123456789abcdef0123456789abcdef0",
		pipePrefix + "0123456789abcdef0123456789abcdeg",
		`\\host\pipe\radlib-elevate-0123456789abcdef0123456789abcdef`, // UNC: NTLM to another host
		`\\?\pipe\radlib-elevate-0123456789abcdef0123456789abcdef`,
		`\\.\PIPE\radlib-elevate-0123456789abcdef0123456789abcdef`,
		`\\.\pipe\other-0123456789abcdef0123456789abcdef`,
		`C:\Users\pat\radlib-elevate-0123456789abcdef0123456789abcdef`,
		`\\.\pipe\radlib-elevate-0123456789abcdef0123456789abcdef\..\x`,
		`\\.\pipe\radlib-elevate-0123456789abcdef0123456789abcde` + "\x00",
	} {
		if validPipeName(s) {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestCheckWinFolderForm(t *testing.T) {
	for p, ok := range map[string]bool{`C:\Program Files\Pad`: true, `C:\Program Files\Pad\`: false, `\\host\share\Pad`: false, `Pad`: false, `C:\a\..\b`: false} {
		if err := winDirForm(p); (err == nil) != ok {
			t.Errorf("%s: %v", p, err)
		}
	}
	if winPathForm(`C:\Program Files\Pad`) == nil {
		t.Error("a folder passed as a program")
	}
}

func TestCheckWinFolder(t *testing.T) {
	const pad = `C:\Program Files\Pad`
	with := func(a winACE) *fakeWin {
		f := stdWindows()
		o := f.objs[pad]
		o.DACL = append(slices.Clone(o.DACL), a)
		f.objs[pad] = o
		return f
	}
	flags := func(a winACE, fl byte) winACE { a.Flags = fl; return a }
	for name, tc := range map[string]struct {
		f    *fakeWin
		p    string
		want string // in the error, "" for none
	}{
		"Program Files":                     {stdWindows(), `C:\Program Files`, ""},
		"a folder in it":                    {stdWindows(), pad, ""},
		"a user's":                          {stdWindows(), `C:\Users\pat\AppData\Local\Programs\Pad`, "owned by"},
		"open to everybody":                 {stdWindows(), `C:\Tools`, "Authenticated Users may"},
		"attributes, for a junction":        {with(allow(sidUsers, fileWriteAttributes)), pad, "write attributes"},
		"extended attributes":               {with(allow(sidUsers, fileWriteEA)), pad, "write extended attributes"},
		"full access to what comes in":      {with(flags(allow(sidUsers, maskFull), flagsIOCIOI)), pad, "what is put in it"},
		"writing to files that come in":     {with(flags(allow(sidUsers, fileWriteData), aceObjectInherit|aceInheritOnly)), pad, "what is put in it"},
		"reading what comes in":             {with(flags(allow(sidUsers, genericRead|genericExecute), flagsIOCIOI)), pad, ""},
		"whoever makes a file":              {with(flags(allow(sidCreatorGroup, genericAll), flagsIOCIOI)), pad, ""},
		"an inherit-only one for nothing":   {with(flags(allow(sidUsers, maskFull), aceInheritOnly)), pad, ""},
		"administrators, for what comes in": {with(flags(allow(sidAdmins, maskFull), flagsIOCIOI)), pad, ""},
	} {
		err := checkWinFolder(tc.f, tc.p)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

func TestCheckMenuFolder(t *testing.T) {
	const (
		data  = `C:\ProgramData`
		menu  = data + `\Microsoft\Windows\Start Menu\Programs`
		admin = "S-1-5-21-1004336348-1177238915-682003330-500"
	)
	std := func(aces ...winACE) *fakeWin {
		f := &fakeWin{drive: driveFixed, objs: map[string]winObject{}}
		// Users can add to ProgramData, and it may be a junction.
		f.objs[data] = winObject{Owner: sidSystem, Attrs: fileAttrDirectory | fileAttrReparse, DACL: []winACE{allow(sidUsers, fileWriteData|fileAppendData)}}
		for p := menu; p != data; p = winDir(p) {
			f.objs[p] = winObject{Owner: sidAdmins, Attrs: fileAttrDirectory, DACL: append([]winACE{allow(sidAdmins, maskFull), allow(sidUsers, maskRX)}, aces...)}
		}
		return f
	}
	link := std()
	o := link.objs[winDir(menu)]
	o.Attrs |= fileAttrReparse
	link.objs[winDir(menu)] = o
	mine := std()
	o = mine.objs[menu]
	o.Owner = sidUser
	mine.objs[menu] = o
	for name, tc := range map[string]struct {
		f    *fakeWin
		want string
	}{
		"as Windows makes it":            {std(), ""},
		"rights to delete":               {std(allow(sidUser, fileDeleteChild|rightDelete)), ""},
		"an administrator's account":     {std(allow(admin, maskFull)), ""},
		"users add files":                {std(allow(sidUsers, fileWriteData)), "add file"},
		"users add folders":              {std(allow(sidUsers, fileAppendData)), "add folder"},
		"users write attributes":         {std(allow(sidUsers, fileWriteAttributes)), "write attributes"},
		"users change its permission":    {std(allow(sidUsers, rightWriteDAC)), "change permissions"},
		"rights to delete what comes in": {std(winACE{Type: aceAllowed, Flags: flagsIOCIOI, Mask: rightDelete, SID: sidUser}), ""},
		"an administrator's, inherited":  {std(winACE{Type: aceAllowed, Flags: flagsIOCIOI, Mask: maskFull, SID: admin}), ""},
		"users write what comes in":      {std(winACE{Type: aceAllowed, Flags: flagsIOCIOI, Mask: maskModify, SID: sidUsers}), "what is put in it"},
		"a link above it":                {link, "reparse point"},
		"a user's":                       {mine, "owned by"},
	} {
		err := checkMenuFolder(tc.f, menu, data, builtinAdmin)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}
