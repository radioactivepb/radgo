package pack

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/encoding/plist"
)

// The ad-hoc signature that "codesign --sign -" gives a bundle: a list of
// the hashes of its resources, _CodeSignature/CodeResources, and in the
// program a signature that holds the hashes of the program's own pages, of
// Info.plist and of that list. It names no signer.

// adHocSign seals the bundle whose Contents folder is contents and signs its
// program, exe in Contents/MacOS, with the identifier id. Nothing but the
// program may change afterwards.
func adHocSign(contents, exe, id string) error {
	info, err := os.ReadFile(filepath.Join(contents, "Info.plist"))
	if err != nil {
		return err
	}
	resources, err := codeResources(contents, exe)
	if err != nil {
		return err
	}
	dir := filepath.Join(contents, "_CodeSignature")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, "CodeResources"), resources, 0o644); err != nil {
		return err
	}
	path := filepath.Join(contents, "MacOS", exe)
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	signed, err := signProgram(b, id, info, resources)
	if err != nil {
		return fmt.Errorf("pack: AdHocSign: %s: %w", exe, err)
	}
	return writeFile(path, signed, 0o755)
}

// codeResources returns the list of the files in contents, with the rules
// codesign uses by default. The program is left out, as it holds the hash of
// this list, and so are Info.plist, whose hash it holds too, and PkgInfo.
func codeResources(contents, exe string) ([]byte, error) {
	files, files2 := map[string]any{}, map[string]any{}
	err := filepath.WalkDir(contents, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(contents, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			return nil
		}
		if rel == "Info.plist" || rel == "PkgInfo" || rel == "MacOS/"+exe {
			return nil
		}
		if err := sealable(rel, d.Type()); err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		h1, h2 := sha1.Sum(b), sha256.Sum256(b)
		files[rel] = h1[:]
		// The rules below leave Finder's files out of the second list only.
		if d.Name() != ".DS_Store" {
			files2[rel] = map[string]any{"hash2": h2[:]}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	rules, rules2 := resourceRules()
	return plist.Marshal(map[string]any{
		"files": files, "files2": files2, "rules": rules, "rules2": rules2,
	}, plist.XML)
}

// sealable reports a file that needs more than a hash in the list: code
// (anything outside Resources), links, localised resources, which the rules
// make optional, and names that codesign may read in another way.
func sealable(rel string, mode fs.FileMode) error {
	var why string
	switch {
	case !strings.HasPrefix(rel, "Resources/"):
		why = "only files in Contents/Resources can be sealed"
	case !mode.IsRegular():
		why = "not a regular file"
	case strings.Contains(strings.ToLower(rel), ".lproj/"):
		why = "localised resources (.lproj) are not supported"
	case !utf8.ValidString(rel) || strings.ContainsFunc(rel, unicode.IsControl) || strings.ContainsAny(rel, "<>&"):
		why = "unsupported character in the name"
	default:
		return nil
	}
	return fmt.Errorf("pack: AdHocSign: %q: %s", rel, why)
}

// resourceRules returns codesign's default rules, "rules" for old systems
// and "rules2" for current ones.
func resourceRules() (rules, rules2 map[string]any) {
	weight := func(w float64) map[string]any { return map[string]any{"weight": w} }
	omit := func(w float64) map[string]any { return map[string]any{"omit": true, "weight": w} }
	optional := map[string]any{"optional": true, "weight": 1000.0}
	nested := map[string]any{"nested": true, "weight": 10.0}
	rules = map[string]any{
		`^Resources/`:                            true,
		`^Resources/.*\.lproj/`:                  optional,
		`^Resources/.*\.lproj/locversion.plist$`: omit(1100),
		`^Resources/Base\.lproj/`:                weight(1010),
		`^version.plist$`:                        true,
	}
	rules2 = map[string]any{
		`.*\.dSYM($|/)`:      weight(11),
		`^(.*/)?\.DS_Store$`: omit(2000),
		`^(Frameworks|SharedFrameworks|PlugIns|Plug-ins|XPCServices|Helpers|MacOS|Library/(Automator|Spotlight|LoginItems))/`: nested,
		`^.*`:                                    true,
		`^Info\.plist$`:                          omit(20),
		`^PkgInfo$`:                              omit(20),
		`^Resources/`:                            weight(20),
		`^Resources/.*\.lproj/`:                  optional,
		`^Resources/.*\.lproj/locversion.plist$`: omit(1100),
		`^Resources/Base\.lproj/`:                weight(1010),
		`^[^/]+$`:                                nested,
		`^embedded\.provisionprofile$`:           weight(20),
		`^version\.plist$`:                       weight(20),
	}
	return rules, rules2
}

// signProgram returns the Mach-O program b, thin or universal, with an
// ad-hoc signature in place of the one it may have in each architecture.
func signProgram(b []byte, id string, info, resources []byte) ([]byte, error) {
	cpus, progs, err := fatSlices(b)
	if err != nil {
		return nil, err
	}
	if progs == nil {
		return signThin(b, id, info, resources)
	}
	var names []string
	for i, p := range progs {
		if progs[i], err = signThin(p, id, info, resources); err != nil {
			return nil, fmt.Errorf("%v: %w", cpus[i], err)
		}
		names = append(names, cpus[i].String())
	}
	return merge(names, progs)
}

// fatSlices returns the architectures of a universal binary, or nothing for a
// thin one. The header is read here, not by debug/macho, which parses every
// entry before the caller can count them: a damaged file may list thousands
// that name the same bytes, and take all memory.
func fatSlices(b []byte) (cpus []macho.Cpu, progs [][]byte, err error) {
	const header, entry = 8, 20
	be := binary.BigEndian
	if len(b) < header || be.Uint32(b) != macho.MagicFat {
		return nil, nil, nil
	}
	bad := errors.New("a universal binary may hold one amd64 and one arm64 program only")
	n := int(be.Uint32(b[4:]))
	if n != 1 && n != 2 || len(b) < header+n*entry {
		return nil, nil, bad
	}
	for i := range n {
		e := b[header+i*entry:]
		cpu := macho.Cpu(be.Uint32(e))
		if cpu != macho.CpuAmd64 && cpu != macho.CpuArm64 || slices.Contains(cpus, cpu) {
			return nil, nil, bad
		}
		off := uint64(be.Uint32(e[8:]))
		end := off + uint64(be.Uint32(e[12:]))
		if end > uint64(len(b)) {
			return nil, nil, fmt.Errorf("%v: the architecture ends past the file", cpu)
		}
		cpus, progs = append(cpus, cpu), append(progs, b[off:end])
	}
	return cpus, progs, nil
}

// The parts of a signature, with the names and values of Apple's cs_blobs.h
// (xnu). They are big-endian, unlike the program around them.
const (
	csMagicEmbeddedSignature = 0xfade0cc0
	csMagicCodeDirectory     = 0xfade0c02
	csMagicRequirements      = 0xfade0c01
	csMagicBlobWrapper       = 0xfade0b01

	csSlotCodeDirectory = 0
	csSlotRequirements  = 2
	csSlotSignature     = 0x10000

	csVersionExecSeg = 0x20400 // the first with the executable segment
	csDirectorySize  = 88      // its fixed part
	csAdHoc          = 2
	csHashSHA256     = 2
	csExecMainBinary = 1
	csPageBits       = 12
	csSpecialSlots   = 3 // Info.plist, requirements, CodeResources

	// The index of the signature, and its two empty blobs.
	csSuperBlobSize    = 12 + 3*8
	csRequirementsSize = 12
	csWrapperSize      = 8

	lcCodeSignature = 0x1d
	lcSegment64     = 0x19

	machHeader64Size   = 32
	segment64Size      = 72
	linkeditCmdSize    = 16      // of an LC_CODE_SIGNATURE command
	segmentAlignment   = 1 << 14 // of arm64, the larger one
	signatureAlignment = 16
)

// signThin signs one architecture. The signature goes at the end of
// __LINKEDIT, the last segment.
func signThin(b []byte, id string, info, resources []byte) ([]byte, error) {
	f, err := macho.NewFile(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	if f.Magic != macho.Magic64 || f.ByteOrder != binary.ByteOrder(le) || f.Type != macho.TypeExec {
		return nil, errors.New("not a 64-bit macOS program")
	}
	text, link := f.Segment("__TEXT"), f.Segment("__LINKEDIT")
	if text == nil || link == nil {
		return nil, errors.New("no __TEXT or __LINKEDIT segment")
	}

	// Where the load commands for __LINKEDIT and the signature are.
	at, linkAt, signAt := machHeader64Size, 0, 0
	for _, l := range f.Loads {
		raw := l.Raw()
		if len(raw) < 8 {
			return nil, errors.New("damaged load command")
		}
		if s, ok := l.(*macho.Segment); ok && s == link && le.Uint32(raw) == lcSegment64 && len(raw) >= segment64Size {
			linkAt = at
		}
		if le.Uint32(raw) == lcCodeSignature {
			if signAt != 0 || len(raw) < linkeditCmdSize {
				return nil, errors.New("damaged signature load command")
			}
			signAt = at
		}
		at += len(raw)
	}
	cmdEnd := machHeader64Size + uint64(f.Cmdsz)
	if linkAt == 0 || uint64(at) != cmdEnd ||
		link.Offset < cmdEnd+linkeditCmdSize || link.Offset > uint64(len(b)) {
		return nil, errors.New("damaged load commands")
	}

	// end is where the program's own data ends.
	end := uint64(len(b))
	if signAt != 0 {
		end = uint64(le.Uint32(b[signAt+8:]))
		if end < link.Offset || end+uint64(le.Uint32(b[signAt+12:])) != uint64(len(b)) {
			return nil, errors.New("the old signature is not at the end")
		}
	} else {
		if link.Filesz != uint64(len(b))-link.Offset {
			return nil, errors.New("__LINKEDIT is not at the end")
		}
		if !roomForCommand(f, uint64(at)) {
			return nil, errors.New("no room for another load command")
		}
	}
	if end > 1<<30 {
		return nil, errors.New("program larger than 1 GiB")
	}

	out := slices.Clone(b[:end])
	for len(out)%signatureAlignment != 0 {
		out = append(out, 0)
	}
	limit := len(out)
	size := signatureSize(limit, id)
	if signAt == 0 {
		signAt = at
		le.PutUint32(out[16:], f.Ncmd+1)
		le.PutUint32(out[20:], f.Cmdsz+linkeditCmdSize)
		le.PutUint32(out[signAt:], lcCodeSignature)
		le.PutUint32(out[signAt+4:], linkeditCmdSize)
	}
	le.PutUint32(out[signAt+8:], uint32(limit))
	le.PutUint32(out[signAt+12:], uint32(size))
	fileSize := uint64(limit+size) - link.Offset
	le.PutUint64(out[linkAt+32:], (fileSize+segmentAlignment-1)&^(segmentAlignment-1)) // vmsize
	le.PutUint64(out[linkAt+48:], fileSize)                                            // filesize

	return append(out, signature(out, id, info, resources, text)...), nil
}

// roomForCommand reports whether another load command fits at at, before the
// data of the first section.
func roomForCommand(f *macho.File, at uint64) bool {
	first := uint64(0)
	for _, s := range f.Sections {
		if o := uint64(s.Offset); o != 0 && (first == 0 || o < first) {
			first = o
		}
	}
	return at+linkeditCmdSize <= first
}

func codePages(limit int) int { return (limit + 1<<csPageBits - 1) >> csPageBits }

func signatureSize(limit int, id string) int {
	return csSuperBlobSize + csDirectorySize + len(id) + 1 +
		(csSpecialSlots+codePages(limit))*sha256.Size + csRequirementsSize + csWrapperSize
}

// signature returns the signature of program, whose length is a multiple of
// 16 and whose header names the signature already. It is signatureSize long.
func signature(program []byte, id string, info, resources []byte, text *macho.Segment) []byte {
	be := binary.BigEndian
	words := func(v ...uint32) (b []byte) {
		for _, w := range v {
			b = be.AppendUint32(b, w)
		}
		return b
	}
	requirements := words(csMagicRequirements, csRequirementsSize, 0)
	wrapper := words(csMagicBlobWrapper, csWrapperSize) // where a certificate's signature would be

	hashAt := csDirectorySize + len(id) + 1 + csSpecialSlots*sha256.Size
	n := codePages(len(program))
	dir := words(csMagicCodeDirectory, uint32(hashAt+n*sha256.Size), csVersionExecSeg, csAdHoc,
		uint32(hashAt), csDirectorySize, csSpecialSlots, uint32(n), uint32(len(program)))
	dir = append(dir, sha256.Size, csHashSHA256, 0, csPageBits)
	dir = append(dir, words(0, 0, 0, 0)...) // spare, scatter, team, spare
	dir = be.AppendUint64(dir, 0)           // no 64-bit limit
	dir = be.AppendUint64(dir, text.Offset)
	dir = be.AppendUint64(dir, text.Filesz)
	dir = be.AppendUint64(dir, csExecMainBinary)
	dir = append(append(dir, id...), 0)
	// The special slots count down to the first page.
	for _, b := range [][]byte{resources, requirements, info} {
		h := sha256.Sum256(b)
		dir = append(dir, h[:]...)
	}
	for p := range slices.Chunk(program, 1<<csPageBits) {
		h := sha256.Sum256(p)
		dir = append(dir, h[:]...)
	}

	at := uint32(csSuperBlobSize)
	sig := words(csMagicEmbeddedSignature,
		uint32(csSuperBlobSize+len(dir)+csRequirementsSize+csWrapperSize), 3,
		csSlotCodeDirectory, at,
		csSlotRequirements, at+uint32(len(dir)),
		csSlotSignature, at+uint32(len(dir))+csRequirementsSize)
	return slices.Concat(sig, dir, requirements, wrapper)
}
