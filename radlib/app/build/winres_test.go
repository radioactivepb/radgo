package build

import (
	"bytes"
	"context"
	"debug/pe"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/app/pack"
	"git.radon.win/radon/radgo/radlib/image/ico"
)

// winresKey names a resource by type and ID.
type winresKey struct{ typ, id uint32 }

// winresParse reads the resource tree of a COFF object (exe false:
// data offsets are section offsets, the relocation addends) or a PE
// image (exe true: data offsets are RVAs), checking every resource has
// one language, 0x0409.
func winresParse(t *testing.T, data []byte, exe bool) map[winresKey][]byte {
	t.Helper()
	f, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var sec *pe.Section
	for _, s := range f.Sections {
		if s.Name == ".rsrc" {
			if sec != nil {
				t.Fatal("two .rsrc sections")
			}
			sec = s
		}
	}
	if sec == nil {
		t.Fatal("no .rsrc section")
	}
	raw, err := sec.Data()
	if err != nil {
		t.Fatal(err)
	}
	base := uint32(0)
	if exe {
		base = sec.VirtualAddress
	} else if int(sec.NumberOfRelocations) != len(sec.Relocs) || len(sec.Relocs) == 0 {
		t.Fatalf("relocations: %d", len(sec.Relocs))
	}
	le := binary.LittleEndian
	entries := func(at uint32) [][2]uint32 {
		if int(at)+16 > len(raw) {
			t.Fatalf("directory at %d past the section", at)
		}
		n := int(le.Uint16(raw[at+12:])) + int(le.Uint16(raw[at+14:]))
		var out [][2]uint32
		for i := 0; i < n; i++ {
			e := raw[int(at)+16+8*i:]
			out = append(out, [2]uint32{le.Uint32(e), le.Uint32(e[4:])})
		}
		return out
	}
	res := map[winresKey][]byte{}
	for _, te := range entries(0) {
		if te[1]&0x80000000 == 0 {
			t.Fatal("type entry is not a directory")
		}
		for _, ie := range entries(te[1] &^ 0x80000000) {
			langs := entries(ie[1] &^ 0x80000000)
			if len(langs) != 1 || langs[0][0] != winLang || langs[0][1]&0x80000000 != 0 {
				t.Fatalf("resource %d/%d languages %v", te[0], ie[0], langs)
			}
			d := raw[langs[0][1]:]
			off, size := le.Uint32(d)-base, le.Uint32(d[4:])
			if !exe {
				found := false
				for _, r := range sec.Relocs {
					found = found || r.VirtualAddress == langs[0][1] && r.SymbolTableIndex == 0
				}
				if !found {
					t.Fatalf("resource %d/%d: data entry not relocated", te[0], ie[0])
				}
			}
			if off%8 != 0 || int(off+size) > len(raw) {
				t.Fatalf("resource %d/%d: data at %d+%d", te[0], ie[0], off, size)
			}
			res[winresKey{te[0], ie[0]}] = raw[off : off+size]
		}
	}
	return res
}

// winresStrings returns the string table of a VERSIONINFO resource and
// its fixed file version.
func winresStrings(t *testing.T, v []byte) (map[string]string, [2]uint32) {
	t.Helper()
	le := binary.LittleEndian
	var node func(b []byte) (key string, value []byte, children [][]byte)
	node = func(b []byte) (string, []byte, [][]byte) {
		n, vlen, typ := int(le.Uint16(b)), int(le.Uint16(b[2:])), le.Uint16(b[4:])
		if n > len(b) || n < 6 {
			t.Fatalf("node length %d of %d", n, len(b))
		}
		b = b[:n]
		i := 6
		var u []uint16
		for ; le.Uint16(b[i:]) != 0; i += 2 {
			u = append(u, le.Uint16(b[i:]))
		}
		i = (i + 2 + 3) &^ 3
		if typ == 1 {
			vlen *= 2
		}
		value := b[i : i+vlen]
		i = (i + vlen + 3) &^ 3
		var kids [][]byte
		for i < n {
			k := int(le.Uint16(b[i:]))
			kids = append(kids, b[i:i+k])
			i = (i + k + 3) &^ 3
		}
		return string(utf16.Decode(u)), value, kids
	}
	key, fixed, kids := node(v)
	if key != "VS_VERSION_INFO" || len(fixed) != 52 || le.Uint32(fixed) != 0xfeef04bd {
		t.Fatalf("root %q, fixed %d bytes", key, len(fixed))
	}
	strs := map[string]string{}
	var trans []byte
	for _, k := range kids {
		name, _, sub := node(k)
		switch name {
		case "StringFileInfo":
			tk, _, ss := node(sub[0])
			if tk != "040904B0" {
				t.Errorf("string table %q", tk)
			}
			for _, s := range ss {
				sk, sv, _ := node(s)
				u := make([]uint16, len(sv)/2)
				for i := range u {
					u[i] = le.Uint16(sv[2*i:])
				}
				if len(u) == 0 || u[len(u)-1] != 0 {
					t.Errorf("%s not terminated", sk)
				}
				strs[sk] = string(utf16.Decode(u[:len(u)-1]))
			}
		case "VarFileInfo":
			_, trans, _ = node(sub[0])
		}
	}
	if !bytes.Equal(trans, []byte{0x09, 0x04, 0xb0, 0x04}) {
		t.Errorf("translation % x", trans)
	}
	return strs, [2]uint32{le.Uint32(fixed[8:]), le.Uint32(fixed[12:])}
}

// winresPNG writes a square PNG of size pixels into dir.
func winresPNG(t *testing.T, dir string, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "icon-"+itoa(w)+"x"+itoa(h)+".png")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func itoa(n int) string {
	var b []byte
	for {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
		if n == 0 {
			return string(b)
		}
	}
}

// winresCheck checks the resources in data against r and the icon
// sizes it should hold.
func winresCheck(t *testing.T, data []byte, exe bool, r *WinResources, sizes []int) {
	t.Helper()
	res := winresParse(t, data, exe)
	group, ok := res[winresKey{winRTGroupIcon, 1}]
	if len(sizes) == 0 {
		if ok {
			t.Error("icon group without icons")
		}
	} else {
		le := binary.LittleEndian
		if !ok || le.Uint16(group[2:]) != 1 || int(le.Uint16(group[4:])) != len(sizes) || len(group) != 6+14*len(sizes) {
			t.Fatalf("icon group % x", group)
		}
		for i, want := range sizes {
			e := group[6+14*i:]
			w := int(e[0])
			if w == 0 {
				w = 256
			}
			id := uint32(le.Uint16(e[12:]))
			img := res[winresKey{winRTIcon, id}]
			if w != want || int(e[1]) != int(e[0]) || le.Uint16(e[6:]) != 32 || int(le.Uint32(e[8:])) != len(img) {
				t.Errorf("icon %d: entry % x, %d bytes", i, e[:14], len(img))
			}
			// Each RT_ICON is a whole PNG (256) or a DIB with its
			// height doubled for the AND mask.
			if want == 256 {
				if !bytes.HasPrefix(img, []byte("\x89PNG")) {
					t.Errorf("icon %d: 256 not PNG", i)
				}
			} else if len(img) < 40 || le.Uint32(img) != 40 || int(le.Uint32(img[4:])) != want || int(le.Uint32(img[8:])) != 2*want {
				t.Errorf("icon %d: DIB header % x", i, img[:min(len(img), 16)])
			}
		}
	}
	man := res[winresKey{winRTManifest, 1}]
	if r.Manifest != nil {
		if !bytes.Equal(man, r.Manifest) {
			t.Error("manifest not as given")
		}
	} else {
		for _, want := range []string{"PerMonitorV2", "<activeCodePage", ">UTF-8<", "<longPathAware", "Microsoft.Windows.Common-Controls", `level="asInvoker"`} {
			if !bytes.Contains(man, []byte(want)) {
				t.Errorf("manifest lacks %s", want)
			}
		}
	}
	strs, _ := winresStrings(t, res[winresKey{winRTVersion, 1}])
	for k, want := range map[string]string{
		"ProductName": r.ProductName, "FileVersion": r.Version, "ProductVersion": r.Version,
		"CompanyName": r.Company, "LegalCopyright": r.Copyright, "OriginalFilename": r.OriginalFilename,
	} {
		if strs[k] != want {
			t.Errorf("%s = %q, want %q", k, strs[k], want)
		}
	}
	if len(res) != len(sizes)+map[bool]int{true: 3, false: 2}[len(sizes) > 0] {
		t.Errorf("%d resources", len(res))
	}
}

func TestWinResSyso(t *testing.T) {
	dir := t.TempDir()
	var icons []string
	for _, s := range []int{16, 24, 32, 48, 256, 512} {
		icons = append(icons, winresPNG(t, dir, s, s))
	}
	icons = append(icons, icons[0]) // a duplicate size is left out
	r := &WinResources{
		Icons:            icons,
		Version:          "v1.2.3-4-g1a2b3c4",
		ProductName:      "Pad Ünicode 𝄞",
		Company:          "Example Ltd",
		Copyright:        "© 2026 Example Ltd",
		OriginalFilename: "pad.exe",
	}
	for arch, m := range winMachines {
		data, err := r.Syso(arch)
		if err != nil {
			t.Fatal(err)
		}
		f, err := pe.NewFile(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if f.Machine != m.machine || len(f.Sections) != 1 || len(f.Symbols) != 1 || f.Symbols[0].Name != ".rsrc" {
			t.Fatalf("%s: machine %#x, %d sections, symbols %v", arch, f.Machine, len(f.Sections), f.Symbols)
		}
		for _, rl := range f.Sections[0].Relocs {
			if rl.Type != m.reloc {
				t.Errorf("%s: relocation type %d", arch, rl.Type)
			}
		}
		winresCheck(t, data, false, r, []int{16, 24, 32, 48, 256})
		again, _ := r.Syso(arch)
		if !bytes.Equal(data, again) {
			t.Errorf("%s: not reproducible", arch)
		}
	}
	data, _ := r.Syso("amd64")
	strs, fixed := winresStrings(t, winresParse(t, data, false)[winresKey{winRTVersion, 1}])
	if fixed != [2]uint32{1<<16 | 2, 3 << 16} {
		t.Errorf("fixed version %#x", fixed)
	}
	if strs["FileDescription"] != r.ProductName || strs["InternalName"] != "pad" {
		t.Errorf("strings %q", strs)
	}

	if _, err := r.Syso("arm"); err == nil {
		t.Error("arm: no error")
	}
	// No icons, a manifest of our own.
	r2 := &WinResources{Manifest: []byte("<assembly/>")}
	data, err := r2.Syso("386")
	if err != nil {
		t.Fatal(err)
	}
	winresCheck(t, data, false, r2, nil)
}

func TestWinResICOInput(t *testing.T) {
	dir := t.TempDir()
	var imgs []image.Image
	for _, s := range []int{256, 32, 16} {
		img := image.NewNRGBA(image.Rect(0, 0, s, s))
		img.Set(1, 1, color.NRGBA{R: 255, A: 255})
		imgs = append(imgs, img)
	}
	var buf bytes.Buffer
	if err := ico.Encode(&buf, imgs); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "app.ico")
	os.WriteFile(p, buf.Bytes(), 0o644)
	r := &WinResources{Icons: []string{p, winresPNG(t, dir, 48, 48)}, Version: "2"}
	data, err := r.Syso("arm64")
	if err != nil {
		t.Fatal(err)
	}
	winresCheck(t, data, false, r, []int{256, 32, 16, 48})
	// The ICO's entries are embedded byte for byte.
	info, _ := new(ico.Decoder).Parse(buf.Bytes())
	res := winresParse(t, data, false)
	for i, e := range info.Entries {
		if !bytes.Equal(res[winresKey{winRTIcon, uint32(i + 1)}], buf.Bytes()[e.Offset:e.Offset+e.Size]) {
			t.Errorf("entry %d changed", i)
		}
	}
}

func TestWinResErrors(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.ico")
	os.WriteFile(bad, []byte("not an icon at all"), 0o644)
	cur := filepath.Join(dir, "a.cur")
	var buf bytes.Buffer
	ico.EncodeCursor(&buf, []image.Image{image.NewNRGBA(image.Rect(0, 0, 16, 16))}, []image.Point{{}})
	os.WriteFile(cur, buf.Bytes(), 0o644)
	for name, r := range map[string]*WinResources{
		"missing":    {Icons: []string{filepath.Join(dir, "nope.png")}},
		"not square": {Icons: []string{winresPNG(t, dir, 16, 32)}},
		"bad ico":    {Icons: []string{bad}},
		"cursor":     {Icons: []string{cur}},
		"nul":        {ProductName: "a\x00b"},
		"long":       {Copyright: strings.Repeat("x", winMaxString+1)},
		"manifest":   {Manifest: make([]byte, winMaxManifest+1)},
	} {
		if _, err := r.Syso("amd64"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	big := filepath.Join(dir, "big.png")
	f, _ := os.Create(big)
	f.Truncate(winMaxIconFile + 1)
	f.Close()
	if _, err := (&WinResources{Icons: []string{big}}).Syso("amd64"); err == nil || !strings.Contains(err.Error(), "over 16 MiB") {
		t.Errorf("big file: %v", err)
	}
	if _, err := (&WinResources{Icons: []string{winresPNG(t, dir, 512, 512)}}).Syso("amd64"); !errors.Is(err, errNoIconImage) {
		t.Errorf("only a 512-pixel icon: %v", err)
	}
}

func TestWinResVersionNumbers(t *testing.T) {
	for v, want := range map[string][4]uint16{
		"":                  {},
		"dev":               {},
		"1":                 {1},
		"v1.2.3":            {1, 2, 3},
		"1.2.3.4.5":         {1, 2, 3, 4},
		"1.2.0-3-gabc":      {1, 2},
		"2.1.0-rc.1":        {2, 1},
		"65535.0.1":         {65535, 0, 1},
		"1.2.3-dirty.4":     {1, 2, 3},
		"1..2":              {1},
		"0001.02":           {1, 2},
		"10.20.30.40-extra": {10, 20, 30, 40},
		"20261219":          {},
		"1.2.100000":        {1, 2},
		"1.65536.3":         {1},
		"1.2.3.65536":       {1, 2, 3},
	} {
		if got := winVersionNumbers(v); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
	for in, want := range map[string]string{"Hello World": "Hello.World", "org.example.Pad": "org.example.Pad", "Ünï": "n", "": "Program", "  ": "Program", "My  App": "My.App", "A - B": "A-B", "a..b. c": "a.b.c", " x_ y ": "x_y", ".v.": "v"} {
		if got := winAssemblyName(in); got != want {
			t.Errorf("assembly name %q = %q", in, got)
		}
	}
}

// TestWinResLink links the object into a Windows program with the go
// command and reads the resources back from the executable.
func TestWinResLink(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	dir := module(t)
	b, _ := newTest(t, dir, "-Dversion=1.0", "exe")
	r := &WinResources{
		Icons:       []string{winresPNG(t, dir, 32, 32), winresPNG(t, dir, 256, 256)},
		Version:     b.Version(),
		ProductName: "Hello",
		Company:     "Example",
	}
	exe := b.Exe("exe", "./cmd/hello", &ExeOptions{Targets: MustTargets("windows/amd64", "windows/386", "windows/arm64", "linux/amd64"), Windows: r})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, tg := range exe.Targets() {
		data, err := os.ReadFile(exe.Binary(tg))
		if err != nil {
			t.Fatal(err)
		}
		if tg.OS != "windows" {
			continue
		}
		want := *r
		want.OriginalFilename = "exe.exe"
		winresCheck(t, data, true, &want, []int{32, 256})
		if _, err := os.Stat(filepath.Join(dir, "cmd/hello", winSysoName(tg.Arch))); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "cmd/hello", winSysoName("amd64"))); err != nil {
		t.Fatal(err)
	}
	if fs, _ := filepath.Glob(filepath.Join(dir, "cmd/hello/*.tmp")); len(fs) != 0 {
		t.Errorf("left %v", fs)
	}

	// Two steps with different resources for one package fail.
	b, _ = newTest(t, dir, "a", "b")
	b.Exe("a", "./cmd/hello", &ExeOptions{Targets: MustTargets("windows/amd64"), Windows: &WinResources{Version: "1"}})
	b.Exe("b", "./cmd/hello", &ExeOptions{Targets: MustTargets("windows/amd64"), Windows: &WinResources{Version: "2"}})
	if err := b.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "different resources") {
		t.Errorf("two resources: %v", err)
	}

	// Another resource file in the package: Exe fails, App leaves them
	// out.
	other, _ := (&WinResources{ProductName: "rsrc"}).Syso("amd64")
	writeFile(t, filepath.Join(dir, "cmd/hello/rsrc_windows_amd64.syso"), string(other))
	// The zz_ file of the first build stays: App must remove it.
	if _, err := os.Stat(filepath.Join(dir, "cmd/hello", winSysoName("amd64"))); err != nil {
		t.Fatal(err)
	}
	b, _ = newTest(t, dir, "exe")
	b.Exe("exe", "./cmd/hello", &ExeOptions{Targets: MustTargets("windows/amd64"), Windows: r})
	var se *StepError
	if err := b.Run(context.Background()); !errors.As(err, &se) || !strings.Contains(err.Error(), "rsrc_windows_amd64.syso") {
		t.Errorf("other resources: %v", err)
	}
	b, _ = newTest(t, dir, "-Dversion=1.0", "binaries")
	b.App(&AppSpec{App: pack.App{ID: "com.example.Hello", Name: "Hello"}, Main: "./cmd/hello", Targets: MustTargets("windows/amd64")})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "dist/bin/windows-amd64/hello.exe"))
	if strs, _ := winresStrings(t, winresParse(t, data, true)[winresKey{winRTVersion, 1}]); strs["ProductName"] != "rsrc" {
		t.Errorf("App replaced the package's resources: %q", strs)
	}
	if _, err := os.Stat(filepath.Join(dir, "cmd/hello", winSysoName("amd64"))); !os.IsNotExist(err) {
		t.Errorf("App wrote resources next to another file: %v", err)
	}

	// NoWindowsResources: App writes nothing into the package.
	os.Remove(filepath.Join(dir, "cmd/hello/rsrc_windows_amd64.syso"))
	b, _ = newTest(t, dir, "-Dversion=1.0", "binaries")
	b.App(&AppSpec{App: pack.App{ID: "com.example.Hello", Name: "Hello"}, Main: "./cmd/hello", Targets: MustTargets("windows/amd64"), NoWindowsResources: true})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cmd/hello", winSysoName("amd64"))); !os.IsNotExist(err) {
		t.Errorf("NoWindowsResources wrote resources: %v", err)
	}
	data, _ = os.ReadFile(filepath.Join(dir, "dist/bin/windows-amd64/hello.exe"))
	if f, err := pe.NewFile(bytes.NewReader(data)); err != nil {
		t.Error(err)
	} else if f.Section(".rsrc") != nil {
		t.Error("NoWindowsResources: program has resources")
	}

	// App with only icons over 256 pixels leaves the icon out.
	big := winresPNG(t, dir, 512, 512)
	b, _ = newTest(t, dir, "-Dversion=1.0", "binaries")
	b.App(&AppSpec{App: pack.App{ID: "com.example.Hello", Name: "Hello", Icons: []string{big}}, Main: "./cmd/hello", Targets: MustTargets("windows/amd64")})
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(dir, "dist/bin/windows-amd64/hello.exe"))
	res := winresParse(t, data, true)
	if _, ok := res[winresKey{winRTGroupIcon, 1}]; ok {
		t.Error("icon from a 512-pixel PNG")
	}
	if _, ok := res[winresKey{winRTVersion, 1}]; !ok {
		t.Error("no version information")
	}
}

// TestWinResLLVM checks the object with llvm-readobj when it is
// installed: an independent reader of the resource tree.
func TestWinResLLVM(t *testing.T) {
	tool, err := exec.LookPath("llvm-readobj")
	if err != nil {
		t.Skip("no llvm-readobj")
	}
	dir := t.TempDir()
	r := &WinResources{Icons: []string{winresPNG(t, dir, 16, 16)}, Version: "1.2.3", ProductName: "Pad"}
	data, err := r.Syso("amd64")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "r.syso")
	os.WriteFile(p, data, 0o644)
	out, err := exec.Command(tool, "--coff-resources", "--relocations", p).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"Type: ICON (ID 3)", "Type: GROUP_ICON (ID 14)", "Type: VERSIONINFO (ID 16)", "Type: MANIFEST (ID 24)", "IMAGE_REL_AMD64_ADDR32NB .rsrc"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("llvm-readobj output lacks %q:\n%s", want, out)
		}
	}
}

// FuzzWinResIcon feeds arbitrary icon files to the reader: it must
// return an error or a valid object, and an ICO's images must come
// from within the file.
func FuzzWinResIcon(f *testing.F) {
	var buf bytes.Buffer
	ico.Encode(&buf, []image.Image{image.NewNRGBA(image.Rect(0, 0, 16, 16)), image.NewNRGBA(image.Rect(0, 0, 256, 256))})
	f.Add(buf.Bytes())
	buf.Reset()
	png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 8, 8)))
	f.Add(buf.Bytes())
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, data []byte) {
		p := filepath.Join(dir, "icon")
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		r := &WinResources{Icons: []string{p}}
		obj, err := r.Syso("amd64")
		if err != nil {
			return
		}
		res := winresParse(t, obj, false)
		isPNG := bytes.HasPrefix(data, []byte("\x89PNG")) // re-encoded
		for k, v := range res {
			if k.typ == winRTIcon && !isPNG && len(v) > len(data) {
				t.Fatalf("icon %d: %d bytes from a %d-byte file", k.id, len(v), len(data))
			}
		}
	})
}

// TestWinResLargeVersion checks that a version part over 65535 (a date
// tag, a build number) never fails the build (#553): the numeric
// version stops at that part, the version strings keep the text.
func TestWinResLargeVersion(t *testing.T) {
	for _, v := range []string{"20261219", "v20261219", "1.2.100000", "1.2.3.99999999999999999999"} {
		b, err := (&WinResources{Version: v}).Syso("amd64")
		if err != nil {
			t.Errorf("version %q: %v", v, err)
			continue
		}
		if !bytes.Contains(b, bytes.TrimSuffix(winUTF16Z(v), []byte{0, 0})) {
			t.Errorf("version %q: string not in the resource", v)
		}
	}
}
