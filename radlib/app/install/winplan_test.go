package install

import (
	"runtime"
	"slices"
	"testing"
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
