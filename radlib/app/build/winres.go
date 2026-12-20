package build

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/image/ico"
)

// WinResources are the resources [Builder.Exe] embeds in the programs
// it builds for Windows: the icon Explorer and the taskbar show, the
// version information on the Details tab of the file's Properties (and
// the name Task Manager shows), and an application manifest. The zero
// value embeds the default manifest only.
//
// Exe writes them as a COFF object (a .syso file) next to the main
// package's sources for the duration of each Windows build; see
// [ExeOptions].Windows. [WinResources.Syso] returns the same object for
// use without Exe, for example from go generate.
type WinResources struct {
	// Icons are PNG or ICO files, joined into the program's icon
	// (resource 1, the one Explorer shows). PNGs must be square; those
	// over 256 pixels are left out, as an icon holds nothing larger.
	// Every entry of an ICO file is used. When two images have the same
	// size and depth, the first is kept. Windows picks the closest size
	// for each use: give 16, 20, 24, 32, 40, 48, 64 and 256 for a sharp
	// icon at every scale. Syso fails when Icons is not empty but none
	// of the files gives an image (only PNGs over 256 pixels).
	Icons []string
	// Version is the program's version, such as "1.2.0" or
	// "1.2.0-3-g1a2b3c4". It is shown as is in the FileVersion and
	// ProductVersion strings; its leading numbers (up to four) are the
	// numeric file and product versions. Windows keeps 16 bits per
	// number, so the numbers stop at the first one over 65535, which and
	// all after it are 0: "20261219" is 0.0.0.0 and "1.2.100000" is
	// 1.2.0.0, with the strings unchanged. A large number never fails
	// the build. Empty means 0.0.0.0 and no version strings.
	Version string
	// ProductName names the product, and Description the program: Task
	// Manager and the Properties dialog show Description. An empty
	// Description means ProductName.
	ProductName, Description string
	// Company and Copyright are the CompanyName and LegalCopyright
	// strings ("Example Ltd", "© 2026 Example Ltd").
	Company, Copyright string
	// OriginalFilename is the program's file name ("pad.exe"). Exe
	// fills it in when empty.
	OriginalFilename string
	// Manifest replaces the default application manifest. Nil means the
	// default: Windows 7 to 11 compatibility, per-monitor (v2) DPI
	// awareness, the UTF-8 code page for the -A functions, long path
	// awareness, common controls version 6, and no elevation
	// (asInvoker).
	Manifest []byte
}

// Resource limits: version strings must fit the 64 KiB VERSIONINFO
// block, and the files read stay small.
const (
	winMaxIconFile = 16 << 20 // bytes of one icon file
	winMaxIcons    = 256      // images in the icon
	winMaxString   = 4096     // UTF-16 units of one version string
	winMaxManifest = 1 << 20  // bytes of the manifest
)

// Resource types, IDs and the language: US English, as rc.exe writes
// by default.
const (
	winRTIcon      = 3
	winRTGroupIcon = 14
	winRTVersion   = 16
	winRTManifest  = 24
	winLang        = 0x0409
	winCodePage    = 1200 // UTF-16LE, in the VERSIONINFO translation
)

// winMachines are the COFF machine and 32-bit image-relative
// relocation types for each GOARCH that Go builds for Windows.
var winMachines = map[string]struct{ machine, reloc uint16 }{
	"386":   {0x014c, 0x0007}, // IMAGE_REL_I386_DIR32NB
	"amd64": {0x8664, 0x0003}, // IMAGE_REL_AMD64_ADDR32NB
	"arm64": {0xaa64, 0x0002}, // IMAGE_REL_ARM64_ADDR32NB
}

// winSysoName returns the file name Exe writes the resources to: the
// _windows_ARCH suffix makes go build link it for that target only.
func winSysoName(goarch string) string {
	return "zz_appbuild_windows_" + goarch + ".syso"
}

// Syso returns the resources as a COFF object for goarch ("386",
// "amd64" or "arm64"). Saved as NAME_windows_GOARCH.syso next to a main
// package's Go files, go build links it into the program for that
// target. A package must have at most one such file per target: the Go
// linker refuses two resource sections. The output depends only on r
// and the icon files, so builds stay reproducible.
func (r *WinResources) Syso(goarch string) ([]byte, error) {
	m, ok := winMachines[goarch]
	if !ok {
		return nil, fmt.Errorf("build: no Windows resources for GOARCH %q", goarch)
	}
	var res []winResource
	icons, err := winIconImages(r.Icons)
	if err != nil {
		return nil, err
	}
	if len(icons) > 0 {
		group := []byte{0, 0, 1, 0, 0, 0}
		binary.LittleEndian.PutUint16(group[4:], uint16(len(icons)))
		for i, ic := range icons {
			id := uint16(i + 1)
			res = append(res, winResource{typ: winRTIcon, id: id, data: ic.data})
			e := make([]byte, 14)
			e[0], e[1] = byte(ic.w), byte(ic.h) // 256 is stored as 0
			e[2] = byte(ic.colors)
			binary.LittleEndian.PutUint16(e[4:], 1)
			binary.LittleEndian.PutUint16(e[6:], uint16(ic.bitCount))
			binary.LittleEndian.PutUint32(e[8:], uint32(len(ic.data)))
			binary.LittleEndian.PutUint16(e[12:], id)
			group = append(group, e...)
		}
		res = append(res, winResource{typ: winRTGroupIcon, id: 1, data: group})
	}
	ver, err := r.versionInfo()
	if err != nil {
		return nil, err
	}
	res = append(res, winResource{typ: winRTVersion, id: 1, data: ver})
	man := r.Manifest
	if man == nil {
		man = winDefaultManifest(r.ProductName, r.Version)
	}
	if len(man) > winMaxManifest {
		return nil, errors.New("build: Windows manifest over 1 MiB")
	}
	res = append(res, winResource{typ: winRTManifest, id: 1, data: man})
	return winCOFF(res, m.machine, m.reloc), nil
}

// winIcon is one image of the icon: its RT_ICON data (a DIB or a PNG
// file) and its directory fields.
type winIcon struct {
	w, h, colors, bitCount int
	data                   []byte
}

// winIconImages reads the icon files: ICO entries as they are, PNGs
// through ico.Encode, so that small sizes are stored as BMP like
// Windows' own icons.
func winIconImages(files []string) ([]winIcon, error) {
	var out []winIcon
	seen := map[[3]int]bool{}
	add := func(ic winIcon) error {
		k := [3]int{ic.w, ic.h, ic.bitCount}
		if seen[k] {
			return nil
		}
		if len(out) == winMaxIcons {
			return fmt.Errorf("build: more than %d icon images", winMaxIcons)
		}
		seen[k] = true
		out = append(out, ic)
		return nil
	}
	for _, f := range files {
		data, err := readLimited(f, winMaxIconFile)
		if err != nil {
			return nil, fmt.Errorf("build: icon: %w", err)
		}
		var ics []winIcon
		if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
			ics, err = winPNGIcon(data)
		} else {
			ics, err = winICOIcons(data)
		}
		if err != nil {
			return nil, fmt.Errorf("build: icon %s: %w", f, err)
		}
		for _, ic := range ics {
			if err := add(ic); err != nil {
				return nil, err
			}
		}
	}
	if len(files) > 0 && len(out) == 0 {
		return nil, errNoIconImage
	}
	return out, nil
}

// errNoIconImage: WinResources.Icons gave no image of 256 pixels or less.
var errNoIconImage = errors.New("build: icon: no image of 256 pixels or less in the icon files")

// winPNGIcon returns the PNG in data as one icon image, or none when it
// is over 256 pixels.
func winPNGIcon(data []byte) ([]winIcon, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width != cfg.Height {
		return nil, fmt.Errorf("not square (%dx%d)", cfg.Width, cfg.Height)
	}
	if cfg.Width > ico.MaxEncodeSize {
		return nil, nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := ico.Encode(&buf, []image.Image{img}); err != nil {
		return nil, err
	}
	return winICOIcons(buf.Bytes())
}

// winICOIcons returns the entries of an ICO file, each checked to
// decode.
func winICOIcons(data []byte) ([]winIcon, error) {
	var d ico.Decoder
	info, err := d.Parse(data)
	if err != nil {
		return nil, err
	}
	if info.Kind != ico.KindIcon {
		return nil, errors.New("a cursor, not an icon")
	}
	var out []winIcon
	for i, e := range info.Entries {
		if _, err := d.DecodeEntry(data, i); err != nil {
			return nil, err
		}
		img := data[e.Offset : e.Offset+e.Size]
		w, h := e.Width, e.Height
		if e.Encoding == ico.EncodingPNG {
			// The directory may say 0 (256) for a PNG of any size;
			// Windows reads the size from the PNG.
			if cfg, err := png.DecodeConfig(bytes.NewReader(img)); err == nil {
				w, h = cfg.Width, cfg.Height
			}
			if w > ico.MaxEncodeSize || h > ico.MaxEncodeSize {
				continue
			}
		}
		bits := e.BitCount
		if bits == 0 {
			bits = 32
		}
		out = append(out, winIcon{w: w, h: h, colors: e.Colors, bitCount: bits, data: img})
	}
	return out, nil
}

// readLimited reads a file of at most max bytes.
func readLimited(name string, max int64) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("%s: over %d MiB", filepath.Base(name), max>>20)
	}
	return data, nil
}

// winVersionNumbers returns the leading numbers of v ("v1.2.3-rc1" is
// 1, 2, 3, 0). The first number over 65535 and all after it are 0 (see
// WinResources.Version): the numeric version is cosmetic, the strings
// carry the real text (#553).
func winVersionNumbers(v string) [4]uint16 {
	var n [4]uint16
	s := strings.TrimPrefix(v, "v")
	for i := 0; i < 4; i++ {
		j := 0
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j == 0 {
			break
		}
		x, err := strconv.ParseUint(s[:j], 10, 16)
		if err != nil {
			break
		}
		n[i] = uint16(x)
		if j == len(s) || s[j] != '.' {
			break
		}
		s = s[j+1:]
	}
	return n
}

// versionInfo returns the RT_VERSION resource: a VS_VERSIONINFO block
// with the fixed file information, one US English Unicode string table
// and its translation.
func (r *WinResources) versionInfo() ([]byte, error) {
	n := winVersionNumbers(r.Version)
	desc := r.Description
	if desc == "" {
		desc = r.ProductName
	}
	strs := []struct{ k, v string }{
		{"CompanyName", r.Company},
		{"FileDescription", desc},
		{"FileVersion", r.Version},
		{"InternalName", strings.TrimSuffix(r.OriginalFilename, ".exe")},
		{"LegalCopyright", r.Copyright},
		{"OriginalFilename", r.OriginalFilename},
		{"ProductName", r.ProductName},
		{"ProductVersion", r.Version},
	}
	var table []winNode
	for _, s := range strs {
		if s.v == "" {
			continue
		}
		if strings.ContainsRune(s.v, 0) {
			return nil, fmt.Errorf("build: Windows %s contains a NUL", s.k)
		}
		u := utf16.Encode([]rune(s.v))
		if len(u) > winMaxString {
			return nil, fmt.Errorf("build: Windows %s over %d characters", s.k, winMaxString)
		}
		val := winUTF16Z(s.v)
		// A string's value length counts UTF-16 units, terminator
		// included.
		table = append(table, winNode{key: s.k, typ: 1, value: val, valueLen: len(val) / 2})
	}
	fixed := make([]byte, 52)
	le := binary.LittleEndian
	le.PutUint32(fixed[0:], 0xfeef04bd) // signature
	le.PutUint32(fixed[4:], 0x00010000) // structure version 1.0
	ms := uint32(n[0])<<16 | uint32(n[1])
	ls := uint32(n[2])<<16 | uint32(n[3])
	le.PutUint32(fixed[8:], ms)       // file version
	le.PutUint32(fixed[12:], ls)      //
	le.PutUint32(fixed[16:], ms)      // product version
	le.PutUint32(fixed[20:], ls)      //
	le.PutUint32(fixed[24:], 0x3f)    // flags mask
	le.PutUint32(fixed[28:], 0)       // flags
	le.PutUint32(fixed[32:], 0x40004) // VOS_NT_WINDOWS32
	le.PutUint32(fixed[36:], 1)       // VFT_APP
	trans := make([]byte, 4)
	le.PutUint16(trans[0:], winLang)
	le.PutUint16(trans[2:], winCodePage)
	root := winNode{
		key: "VS_VERSION_INFO", value: fixed, valueLen: len(fixed),
		children: []winNode{
			{key: "StringFileInfo", typ: 1, children: []winNode{
				{key: fmt.Sprintf("%04X%04X", winLang, winCodePage), typ: 1, children: table},
			}},
			{key: "VarFileInfo", typ: 1, children: []winNode{
				{key: "Translation", value: trans, valueLen: len(trans)},
			}},
		},
	}
	b := root.encode()
	if len(b) > 0xffff {
		return nil, errors.New("build: Windows version information over 64 KiB")
	}
	return b, nil
}

// winNode is one block of a VERSIONINFO resource: wLength,
// wValueLength, wType, the key, the value and the children, each
// aligned to 4 bytes.
type winNode struct {
	key      string
	typ      uint16 // 1 for text, 0 for binary
	value    []byte
	valueLen int
	children []winNode
}

func (n *winNode) encode() []byte {
	b := make([]byte, 6)
	b = append(b, winUTF16Z(n.key)...)
	b = winPad4(b)
	b = append(b, n.value...)
	for i := range n.children {
		b = winPad4(b)
		b = append(b, n.children[i].encode()...)
	}
	binary.LittleEndian.PutUint16(b[0:], uint16(len(b)))
	binary.LittleEndian.PutUint16(b[2:], uint16(n.valueLen))
	binary.LittleEndian.PutUint16(b[4:], n.typ)
	return b
}

func winPad4(b []byte) []byte {
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// winUTF16Z returns s in UTF-16LE with a terminating zero.
func winUTF16Z(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 0, 2*len(u)+2)
	for _, c := range u {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return append(b, 0, 0)
}

// winDefaultManifest returns the default application manifest.
func winDefaultManifest(name, version string) []byte {
	n := winVersionNumbers(version)
	id := winAssemblyName(name)
	return []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="` + id + `" version="` + fmt.Sprintf("%d.%d.%d.%d", n[0], n[1], n[2], n[3]) + `" processorArchitecture="*"/>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
      <supportedOS Id="{1f676c76-80e1-4239-95bb-83d0f6d0da78}"/>
      <supportedOS Id="{4a2f28e3-53b9-4441-ba9c-d69d4a4a6e38}"/>
      <supportedOS Id="{35138b9a-5d96-4fbd-8e2d-a2440225f93a}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2, PerMonitor</dpiAwareness>
      <longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware>
      <activeCodePage xmlns="http://schemas.microsoft.com/SMI/2019/WindowsSettings">UTF-8</activeCodePage>
    </windowsSettings>
  </application>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
</assembly>
`)
}

// winAssemblyName returns name as an assembly identity name: letters,
// digits, dots, hyphens and underscores only ("Program" when nothing is
// left). A run of spaces and dots becomes one dot, or nothing next to a
// hyphen or underscore: "My  App" is My.App, "A - B" is A-B.
func winAssemblyName(name string) string {
	var out []byte
	sep := false
	for _, c := range []byte(name) {
		switch {
		case c == ' ' || c == '.':
			sep = true
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
			if sep && len(out) > 0 {
				if last := out[len(out)-1]; last != '-' && last != '_' && c != '-' && c != '_' {
					out = append(out, '.')
				}
			}
			sep = false
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return "Program"
	}
	return string(out)
}

// winResource is one resource: type, ID and data.
type winResource struct {
	typ, id uint16
	data    []byte
}

// winCOFF writes res as an object file with one .rsrc section in the
// layout rc.exe and cvtres use: three levels of directories (type, ID,
// language), the data entries, then the data, each aligned to 8 bytes.
// Each data entry's offset is relocated against the section, so the
// linker turns it into an RVA.
func winCOFF(res []winResource, machine, relocType uint16) []byte {
	sort.SliceStable(res, func(i, j int) bool {
		if res[i].typ != res[j].typ {
			return res[i].typ < res[j].typ
		}
		return res[i].id < res[j].id
	})
	var types []uint16
	byType := map[uint16][]int{}
	for i, r := range res {
		if len(byType[r.typ]) == 0 {
			types = append(types, r.typ)
		}
		byType[r.typ] = append(byType[r.typ], i)
	}
	const dirSize, entSize, dataEntSize = 16, 8, 16
	// Sizes: the type directory, one ID directory per type, one
	// language directory per resource, then the data entries.
	off := dirSize + entSize*len(types)
	idDir := map[uint16]int{}
	for _, t := range types {
		idDir[t] = off
		off += dirSize + entSize*len(byType[t])
	}
	langDir := make([]int, len(res))
	for i := range res {
		langDir[i] = off
		off += dirSize + entSize
	}
	dataEnt := make([]int, len(res))
	for i := range res {
		dataEnt[i] = off
		off += dataEntSize
	}
	dataOff := make([]int, len(res))
	for i, r := range res {
		off = (off + 7) &^ 7
		dataOff[i] = off
		off += len(r.data)
	}
	size := (off + 7) &^ 7
	sec := make([]byte, size)
	le := binary.LittleEndian
	dir := func(at, n int) {
		le.PutUint16(sec[at+14:], uint16(n)) // ID entries
	}
	entry := func(at int, id uint32, target int, sub bool) {
		le.PutUint32(sec[at:], id)
		v := uint32(target)
		if sub {
			v |= 0x80000000
		}
		le.PutUint32(sec[at+4:], v)
	}
	dir(0, len(types))
	for i, t := range types {
		entry(dirSize+entSize*i, uint32(t), idDir[t], true)
		dir(idDir[t], len(byType[t]))
		for j, ri := range byType[t] {
			entry(idDir[t]+dirSize+entSize*j, uint32(res[ri].id), langDir[ri], true)
		}
	}
	var relocs []int
	for i, r := range res {
		dir(langDir[i], 1)
		entry(langDir[i]+dirSize, winLang, dataEnt[i], false)
		le.PutUint32(sec[dataEnt[i]:], uint32(dataOff[i])) // relocated to an RVA
		le.PutUint32(sec[dataEnt[i]+4:], uint32(len(r.data)))
		relocs = append(relocs, dataEnt[i])
		copy(sec[dataOff[i]:], r.data)
	}

	const hdrSize, secHdrSize, relocSize = 20, 40, 10
	rawPtr := hdrSize + secHdrSize
	relocPtr := rawPtr + len(sec)
	symPtr := relocPtr + relocSize*len(relocs)
	out := make([]byte, symPtr, symPtr+18+4)
	le.PutUint16(out[0:], machine)
	le.PutUint16(out[2:], 1) // sections
	le.PutUint32(out[8:], uint32(symPtr))
	le.PutUint32(out[12:], 1) // symbols
	sh := out[hdrSize:]
	copy(sh, ".rsrc")
	le.PutUint32(sh[16:], uint32(len(sec)))
	le.PutUint32(sh[20:], uint32(rawPtr))
	le.PutUint32(sh[24:], uint32(relocPtr))
	le.PutUint16(sh[32:], uint16(len(relocs)))
	le.PutUint32(sh[36:], 0x40000040) // initialized data, readable
	copy(out[rawPtr:], sec)
	for i, at := range relocs {
		rl := out[relocPtr+relocSize*i:]
		le.PutUint32(rl[0:], uint32(at))
		le.PutUint32(rl[4:], 0) // the section symbol
		le.PutUint16(rl[8:], relocType)
	}
	// The section symbol: ".rsrc", section 1, static.
	sym := make([]byte, 18)
	copy(sym, ".rsrc")
	le.PutUint16(sym[12:], 1)
	sym[16] = 3 // IMAGE_SYM_CLASS_STATIC
	out = append(out, sym...)
	return append(out, 4, 0, 0, 0) // empty string table
}
