package install

import (
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// escapeCases are checked against syscall.EscapeArg and
// CommandLineToArgvW on Windows (windows_test.go).
var escapeCases = []struct{ in, want string }{
	{"", `""`},
	{"a", "a"},
	{"a b", `"a b"`},
	{"a\tb", "\"a\tb\""},
	{`a"b`, `a\"b`},
	{`a\b`, `a\b`},
	{`a\"b`, `a\\\"b`},
	{`a b\`, `"a b\\"`},
	{`a b\\`, `"a b\\\\"`},
	{`"`, `\"`},
	{`\`, `\`},
	{`--radlib-uninstall`, `--radlib-uninstall`},
	{`C:\Program Files\x\`, `"C:\Program Files\x\\"`},
	{`a "b c" d`, `"a \"b c\" d"`},
}

func TestEscapeArg(t *testing.T) {
	for _, c := range escapeCases {
		if got := escapeArg(c.in); got != c.want {
			t.Errorf("escapeArg(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCommandLine(t *testing.T) {
	got, err := commandLine(`C:\Users\a b\Pad.exe`, []string{"--radlib-uninstall", "x y"})
	if want := `"C:\Users\a b\Pad.exe" --radlib-uninstall "x y"`; err != nil || got != want {
		t.Errorf("commandLine = %q, %v; want %q", got, err, want)
	}
	if _, err := commandLine(`C:\a"b.exe`, nil); err == nil {
		t.Error("a quote in the program path was accepted")
	}
	if _, err := commandLine(`C:\a.exe`, []string{"a\nb"}); err == nil {
		t.Error("a line break in an argument was accepted")
	}
}

func TestUninstallValues(t *testing.T) {
	a := &App{ID: "org.example.Pad", Name: "Pad", Version: "1.2", Publisher: "Example", Homepage: "https://example.org"}
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	vals, err := uninstallValues(a, &Options{}, `C:\P\Pad`, `C:\P\Pad\Pad.exe`, 3000, now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]regValue{}
	for _, v := range vals {
		got[v.name] = v
	}
	for name, want := range map[string]string{
		"DisplayName": "Pad", "DisplayVersion": "1.2", "Publisher": "Example", "URLInfoAbout": "https://example.org",
		"DisplayIcon": `C:\P\Pad\Pad.exe,0`, "InstallLocation": `C:\P\Pad`, "InstallDate": "20261221",
		"UninstallString": `"C:\P\Pad\Pad.exe" --radlib-uninstall`, "QuietUninstallString": `"C:\P\Pad\Pad.exe" --radlib-uninstall`,
	} {
		if v := got[name]; v.isDW || v.str != want {
			t.Errorf("%s = %+v, want %q", name, v, want)
		}
	}
	for name, want := range map[string]uint32{"NoModify": 1, "NoRepair": 1, "EstimatedSize": 3} {
		if v := got[name]; !v.isDW || v.dword != want {
			t.Errorf("%s = %+v, want %d", name, v, want)
		}
	}
	vals, _ = uninstallValues(&App{ID: "a.b", Name: "B"}, &Options{UninstallArgs: []string{"uninstall", "--quiet"}}, `C:\B`, `C:\B\B.exe`, 0, now)
	for _, v := range vals {
		if v.name == "DisplayVersion" || v.name == "Publisher" || v.name == "URLInfoAbout" {
			t.Errorf("empty %s written", v.name)
		}
		if v.name == "UninstallString" && v.str != `"C:\B\B.exe" uninstall --quiet` {
			t.Errorf("UninstallString = %q", v.str)
		}
	}
	if _, err := uninstallValues(a, &Options{UninstallArgs: []string{}}, `C:\B`, `C:\B\B.exe`, 0, now); err == nil {
		t.Error("empty UninstallArgs accepted")
	}
}

func TestWindowsFolders(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix-style absolute paths")
	}
	f, err := windowsFolders("/u/Programs", "/u/Start Menu/Programs", "/u/Desktop", "Pad")
	if err != nil {
		t.Fatal(err)
	}
	if f.def != "/u/Programs/Pad" || !slices.Equal(f.others, []string{"/u/Start Menu/Programs", "/u/Desktop"}) ||
		!slices.Equal(f.owned, []string{"/u/Start Menu/Programs/Pad.lnk", "/u/Desktop/Pad.lnk"}) {
		t.Errorf("windowsFolders = %+v", f)
	}
	if _, err := windowsFolders("", "/a", "/b", "Pad"); err == nil {
		t.Error("an unknown folder was accepted")
	}
}

func TestManagedWindows(t *testing.T) {
	pf := []string{`C:\Program Files`, `C:\Program Files (x86)`, ""}
	for src, want := range map[string]bool{
		`C:\Program Files\Pad\Pad.exe`:                          true,
		`c:\program files (x86)\Pad\Pad.exe`:                    true,
		`C:\Program Files Extra\Pad.exe`:                        false,
		`C:\Users\a\Downloads\Pad.exe`:                          false,
		`C:\Users\a\AppData\Local\Programs\Pad\Pad.exe`:         false,
		`C:\Program Files\WindowsApps\Pad_1.0_x64__abc\Pad.exe`: true,
		`D:\WindowsApps\Pad\Pad.exe`:                            true,
	} {
		if got := managedWindows(src, pf); got != want {
			t.Errorf("managedWindows(%q) = %v", src, got)
		}
	}
}

func TestUninstallValuesUninstaller(t *testing.T) {
	dir := filepath.Join("base", "Pad")
	vals, err := uninstallValues(&App{ID: "org.example.Pad", Name: "Pad"}, &Options{Uninstaller: "bin/uninstall.exe"},
		dir, filepath.Join(dir, "Pad.exe"), 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cmd := `"` + filepath.Join(dir, "bin", "uninstall.exe") + `" --radlib-uninstall`
	for name, want := range map[string]string{
		"UninstallString":      cmd,
		"QuietUninstallString": cmd + " --silent",
		"DisplayIcon":          filepath.Join(dir, "Pad.exe") + ",0",
	} {
		i := slices.IndexFunc(vals, func(v regValue) bool { return v.name == name })
		if i < 0 || vals[i].str != want {
			t.Errorf("%s: %+v, want %q", name, vals, want)
		}
	}
}

func TestCheckWindowsFiles(t *testing.T) {
	files := func(names ...string) fstest.MapFS {
		m := fstest.MapFS{}
		for _, n := range names {
			m[n] = &fstest.MapFile{Data: []byte("x")}
		}
		return m
	}
	link := fstest.MapFS{"app.exe": &fstest.MapFile{Data: []byte("x"), Mode: fs.ModeSymlink}}
	for _, c := range []struct {
		name                 string
		files                fs.FS
		program, uninstaller string
		want                 string // in the error; "" for none
	}{
		{"none", nil, "", "", ""},
		{"plain", files("a.txt", "data/b"), "", "", ""},
		{"own name, the running program", files("Pad.exe", "a"), "", "", ""},
		{"own name deeper", files("sub/Pad.exe"), "", "", ""},
		{"program and uninstaller", files("app.exe", "uninstall.exe"), "app.exe", "uninstall.exe", ""},
		{"program under its own name", files("Pad.exe"), "Pad.exe", "", ""},
		{"program under its own name, other case", files("pad.exe"), "pad.exe", "", ""},
		{"program in a folder", files("bin/x.exe"), "bin/x.exe", "", ""},
		{"a stream", files("a:b"), "", "", `\ : *`},
		{"a device", files("data/nul.txt"), "", "", "device"},
		{"trailing dot", files("a./b"), "", "", "dot or space"},
		{"case", files("A.dll", "a.dll"), "", "", "only in case"},
		{"own name in other case", files("PAD.EXE"), "", "", "installed program's"},
		{"own name as a folder", files("Pad.exe/x"), "", "", "installed program's"},
		{"own name beside the program", files("app.exe", "pad.exe"), "app.exe", "", "installed program's"},
		{"no Files", nil, "app.exe", "", "not a file in"},
		{"missing", files("a"), "app.exe", "", "not a regular file"},
		{"a folder", files("app.exe/x"), "app.exe", "", "not a regular file"},
		{"a link", link, "app.exe", "", "not a regular file"},
		{"not a valid path", files("app.exe"), "./app.exe", "", "not a file in"},
		{"climbing", files("app.exe"), "", "../app.exe", "not a file in"},
		{"missing uninstaller", files("app.exe"), "app.exe", "uninstall.exe", "not a regular file"},
		{"uninstaller is the program", files("app.exe"), "app.exe", "app.exe", "is the program"},
	} {
		err := checkWindowsFiles(c.files, "Pad.exe", c.program, c.uninstaller)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

func TestEmptyValues(t *testing.T) {
	a := &App{ID: "org.example.Pad", Name: "Pad", Version: "1", Publisher: "Example", Homepage: "https://example.org"}
	for _, want := range [][]string{nil, {"DisplayVersion", "Publisher", "URLInfoAbout"}} {
		vals, err := uninstallValues(a, &Options{}, `C:\P\Pad`, `C:\P\Pad\Pad.exe`, 0, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		if got := emptyValues(vals); !slices.Equal(got, want) {
			t.Errorf("emptyValues = %q, want %q", got, want)
		}
		a.Version, a.Publisher, a.Homepage = "", "", ""
	}
}
