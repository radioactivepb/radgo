package pack

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"debug/macho"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/encoding/plist"
)

// signedApp is an App with a resource, ready to be signed, and its output
// folder.
func signedApp(t *testing.T, exe string) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	res := filepath.Join(dir, "res")
	os.MkdirAll(filepath.Join(res, "sounds"), 0o755)
	os.WriteFile(filepath.Join(res, "a.txt"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(res, "sounds", "b c.txt"), []byte("b"), 0o644)
	os.WriteFile(filepath.Join(res, ".DS_Store"), []byte("finder"), 0o644)
	icon := filepath.Join(dir, "icon.png")
	os.WriteFile(icon, pngOf(t, 256), 0o644)
	out := filepath.Join(dir, "dist")
	os.Mkdir(out, 0o755)
	return &App{
		ID: "org.example.Signed", Name: "Signed App", Version: "1.0", Executable: exe,
		Icons: []string{icon}, Resources: map[string]string{"data": res}, AdHocSign: true,
	}, out
}

func TestAdHocSign(t *testing.T) {
	dir := t.TempDir()
	amd, arm := buildDarwin(t, dir, "amd64"), buildDarwin(t, dir, "arm64")
	universal := filepath.Join(dir, "hello")
	if err := Universal(universal, amd, arm); err != nil {
		t.Fatal(err)
	}
	for name, exe := range map[string]string{"amd64": amd, "arm64": arm, "universal": universal} {
		t.Run(name, func(t *testing.T) {
			app, out := signedApp(t, exe)
			p, err := app.Bundle(out)
			if err != nil {
				t.Fatal(err)
			}
			contents := filepath.Join(p, "Contents")
			prog := filepath.Join(contents, "MacOS", filepath.Base(exe))
			signed, err := os.ReadFile(prog)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(exe)
			if err != nil {
				t.Fatal(err)
			}
			checkPrograms(t, before, signed, contents, app.ID)
			if st, _ := os.Stat(prog); runtime.GOOS != "windows" && st.Mode().Perm() != 0o755 {
				t.Errorf("program mode %v", st.Mode())
			}
			checkResources(t, contents)

			// Signing what is signed already changes nothing.
			again, out2 := signedApp(t, prog)
			p2, err := again.Bundle(out2)
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(p2, "Contents", "MacOS", filepath.Base(prog)))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(b, signed) {
				t.Error("signing again gives another program")
			}

			// An Apple silicon Mac kills a program with a bad signature.
			if runtime.GOOS == "darwin" && (name == "universal" || name == runtime.GOARCH) {
				if out, err := exec.Command(prog).CombinedOutput(); err != nil {
					t.Errorf("the signed program does not run: %v\n%s", err, out)
				}
			}
			// On a Mac, ask Apple's own tool.
			if codesign, err := exec.LookPath("codesign"); err == nil && runtime.GOOS == "darwin" {
				cmd := exec.Command(codesign, "--verify", "--strict", "--all-architectures", "--verbose=4", p)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("codesign: %v\n%s", err, out)
				}
			}
		})
	}
}

func checkPrograms(t *testing.T, before, after []byte, contents, id string) {
	t.Helper()
	fat, err := macho.NewFatFile(bytes.NewReader(after))
	if err == macho.ErrNotFat {
		checkSignature(t, before, after, contents, id)
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	was, err := macho.NewFatFile(bytes.NewReader(before))
	if err != nil {
		t.Fatal(err)
	}
	if len(fat.Arches) != len(was.Arches) {
		t.Fatalf("%d architectures, were %d", len(fat.Arches), len(was.Arches))
	}
	for i, a := range fat.Arches {
		w := was.Arches[i]
		if a.Cpu != w.Cpu || a.Offset%(1<<a.Align) != 0 {
			t.Fatalf("architecture %v at %d", a.Cpu, a.Offset)
		}
		checkSignature(t, before[w.Offset:w.Offset+w.Size], after[a.Offset:a.Offset+a.Size], contents, id)
	}
}

// checkSignature verifies a thin program's signature as the system does:
// from the load command to each hash. The numbers are those of cs_blobs.h,
// written out so that a slip in the constants shows.
func checkSignature(t *testing.T, before, b []byte, contents, id string) {
	t.Helper()
	f, err := macho.NewFile(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	was, err := macho.NewFile(bytes.NewReader(before))
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range was.Sections {
		if s.Offset == 0 {
			continue // no data in the file
		}
		x, errX := s.Data()
		y, errY := f.Sections[i].Data()
		if errX != nil || errY != nil || !bytes.Equal(x, y) {
			t.Errorf("section %s changed (%v, %v)", s.Name, errX, errY)
		}
	}
	le, be := binary.LittleEndian, binary.BigEndian
	var off, size uint32
	for _, l := range f.Loads {
		if raw := l.Raw(); le.Uint32(raw) == 0x1d {
			if off != 0 {
				t.Fatal("two signatures")
			}
			off, size = le.Uint32(raw[8:]), le.Uint32(raw[12:])
		}
	}
	if off == 0 || int(off+size) != len(b) {
		t.Fatalf("signature at %d with %d bytes in a file of %d", off, size, len(b))
	}
	link := f.Segment("__LINKEDIT")
	if link.Offset+link.Filesz != uint64(len(b)) || link.Memsz < link.Filesz {
		t.Errorf("__LINKEDIT: %+v, file of %d", link.SegmentHeader, len(b))
	}
	sig := b[off:]
	if be.Uint32(sig) != 0xfade0cc0 || int(be.Uint32(sig[4:])) != len(sig) {
		t.Fatalf("super blob % x", sig[:12])
	}
	blobs := map[uint32][]byte{}
	for i := range be.Uint32(sig[8:]) {
		e := sig[12+8*i:]
		p := sig[be.Uint32(e[4:]):]
		blobs[be.Uint32(e)] = p[:be.Uint32(p[4:])]
	}
	dir, requirements, wrapper := blobs[0], blobs[2], blobs[0x10000]
	text := f.Segment("__TEXT")
	for _, v := range []struct {
		name      string
		got, want uint64
	}{
		{"magic", uint64(be.Uint32(dir)), 0xfade0c02},
		{"version", uint64(be.Uint32(dir[8:])), 0x20400},
		{"flags (ad hoc)", uint64(be.Uint32(dir[12:])), 2},
		{"hash size", uint64(dir[36]), sha256.Size},
		{"hash type (SHA-256)", uint64(dir[37]), 2},
		{"page size", uint64(dir[39]), 12},
		{"team", uint64(be.Uint32(dir[48:])), 0},
		{"executable segment", be.Uint64(dir[64:]), text.Offset},
		{"executable segment size", be.Uint64(dir[72:]), text.Filesz},
		{"executable segment flags (main program)", be.Uint64(dir[80:]), 1},
		{"requirements magic", uint64(be.Uint32(requirements)), 0xfade0c01},
		{"empty signature magic", uint64(be.Uint32(wrapper)), 0xfade0b01},
		{"empty signature size", uint64(len(wrapper)), 8},
	} {
		if v.got != v.want {
			t.Errorf("%s: %#x, want %#x", v.name, v.got, v.want)
		}
	}
	if got := string(dir[be.Uint32(dir[20:]):][:len(id)+1]); got != id+"\x00" {
		t.Errorf("identifier %q", got)
	}
	hashes, special, n := int(be.Uint32(dir[16:])), be.Uint32(dir[24:]), int(be.Uint32(dir[28:]))
	hash := func(slot int) []byte { return dir[hashes+slot*32:][:32] }
	if limit := be.Uint32(dir[32:]); limit != off || n != (int(limit)+4095)/4096 {
		t.Errorf("limit %d, %d pages, signature at %d", limit, n, off)
	}
	for i := range n {
		page := b[i*4096 : min((i+1)*4096, int(off))]
		if h := sha256.Sum256(page); !bytes.Equal(h[:], hash(i)) {
			t.Errorf("wrong hash of page %d", i)
		}
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(contents, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if special != 3 {
		t.Fatalf("%d special slots", special)
	}
	for i, b := range [][]byte{read("Info.plist"), requirements, read("_CodeSignature/CodeResources")} {
		if h := sha256.Sum256(b); !bytes.Equal(h[:], hash(-1-i)) {
			t.Errorf("wrong hash in special slot %d", i+1)
		}
	}
}

func checkResources(t *testing.T, contents string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(contents, "_CodeSignature", "CodeResources"))
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Files  map[string][]byte `plist:"files"`
		Files2 map[string]struct {
			Hash2 []byte `plist:"hash2"`
		} `plist:"files2"`
		Rules  map[string]any `plist:"rules"`
		Rules2 map[string]any `plist:"rules2"`
	}
	if _, err := plist.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	want := []string{"Resources/AppIcon.icns", "Resources/data/a.txt", "Resources/data/sounds/b c.txt"}
	for _, name := range want {
		b, err := os.ReadFile(filepath.Join(contents, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		h1, h2 := sha1.Sum(b), sha256.Sum256(b)
		if !bytes.Equal(list.Files2[name].Hash2, h2[:]) || !bytes.Equal(list.Files[name], h1[:]) {
			t.Errorf("%s: not listed with its hashes", name)
		}
	}
	// .DS_Store is in the old list only, as codesign's rules have it.
	if len(list.Files2) != len(want) || len(list.Files) != len(want)+1 {
		t.Errorf("CodeResources lists %d and %d files", len(list.Files), len(list.Files2))
	}
	// The rules codesign reads for what is sealed here.
	ds, _ := list.Rules2[`^(.*/)?\.DS_Store$`].(map[string]any)
	res, _ := list.Rules2[`^Resources/`].(map[string]any)
	if list.Rules[`^Resources/`] != true || ds["omit"] != true || ds["weight"] != 2000.0 || res["weight"] != 20.0 {
		t.Errorf("rules %v, rules2 %v", list.Rules, list.Rules2)
	}
}

func TestAdHocSignRefuses(t *testing.T) {
	dir := t.TempDir()
	exe := buildDarwin(t, dir, "arm64")
	file := filepath.Join(dir, "x")
	os.WriteFile(file, []byte("x"), 0o644)
	script := filepath.Join(dir, "script")
	os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755)
	for name, tc := range map[string]struct {
		change func(*App)
		want   string
	}{
		"programs":  {func(a *App) { a.Programs = []string{file} }, "Programs"},
		"localised": {func(a *App) { a.Resources = map[string]string{"de.lproj/a.strings": file} }, "lproj"},
		"character": {func(a *App) { a.Resources = map[string]string{"a&b": file} }, "character"},
		"script":    {func(a *App) { a.Executable = script }, "script"},
	} {
		app, out := signedApp(t, exe)
		tc.change(app)
		_, err := app.Bundle(out)
		if err == nil || !strings.HasPrefix(err.Error(), "pack: AdHocSign: ") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
		if ents, _ := os.ReadDir(out); len(ents) != 0 {
			t.Errorf("%s: left %v", name, ents)
		}
	}
}

// A universal binary's header may name the same bytes many times; reading it
// must not parse them all.
func TestSignProgramFatHeader(t *testing.T) {
	be := binary.BigEndian
	fat := func(cpus ...macho.Cpu) []byte {
		b := make([]byte, 8+20*len(cpus)+8192)
		be.PutUint32(b, macho.MagicFat)
		be.PutUint32(b[4:], uint32(len(cpus)))
		for i, c := range cpus {
			e := b[8+20*i:]
			be.PutUint32(e, uint32(c))
			be.PutUint32(e[4:], uint32(i)) // a subtype of its own
			be.PutUint32(e[8:], uint32(8+20*len(cpus)))
			be.PutUint32(e[12:], 8192)
		}
		return b
	}
	many := make([]macho.Cpu, 20000)
	for i := range many {
		many[i] = macho.CpuArm64
	}
	for name, b := range map[string][]byte{
		"many":  fat(many...),
		"twice": fat(macho.CpuArm64, macho.CpuArm64),
		"other": fat(macho.CpuPpc64),
		"none":  fat(),
		"short": fat(macho.CpuArm64)[:20],
	} {
		if _, _, err := fatSlices(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// machO is the smallest program signThin takes: a header, the two segments
// it looks at, one section and no signature.
func machO() []byte {
	le := binary.LittleEndian
	b := make([]byte, 8192)
	le.PutUint32(b, 0xfeedfacf)
	le.PutUint32(b[4:], uint32(macho.CpuArm64))
	le.PutUint32(b[12:], uint32(macho.TypeExec))
	le.PutUint32(b[16:], 2)
	le.PutUint32(b[20:], 152+72)
	text := b[32:]
	le.PutUint32(text, 0x19)
	le.PutUint32(text[4:], 152)
	copy(text[8:], "__TEXT")
	le.PutUint64(text[48:], 4096) // filesize
	le.PutUint32(text[64:], 1)    // sections
	le.PutUint32(text[72+48:], 1024)
	link := b[32+152:]
	le.PutUint32(link, 0x19)
	le.PutUint32(link[4:], 72)
	copy(link[8:], "__LINKEDIT")
	le.PutUint64(link[40:], 4096)
	le.PutUint64(link[48:], 4096)
	return b
}

func FuzzSignProgram(f *testing.F) {
	signed, err := signProgram(machO(), "org.example.a", nil, nil)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(machO())
	f.Add(signed)
	fat, err := merge([]string{"a"}, [][]byte{signed})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(fat)
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<20 {
			return
		}
		signProgram(b, "org.example.a", nil, nil)
	})
}
