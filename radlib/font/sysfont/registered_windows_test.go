//go:build windows

package sysfont

import (
	"slices"
	"syscall"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// The values of a key and of its subkeys, as packages register their fonts.
func TestRegistryFonts(t *testing.T) {
	const key = `Software\radgo-sysfont-test`
	win32.RegDeleteTree(win32.HKEY_CURRENT_USER, key)
	t.Cleanup(func() { win32.RegDeleteTree(win32.HKEY_CURRENT_USER, key) })
	set := func(sub, name, value string) {
		t.Helper()
		if err := win32.RegSetString(win32.HKEY_CURRENT_USER, key+sub, name, value); err != nil {
			t.Fatal(err)
		}
	}
	set("", "One (TrueType)", `C:\fonts\one.ttf`)
	set("", "Two (TrueType)", `two.ttf`)
	// As Windows Terminal's package has them on a real machine: named
	// after the files, not the fonts.
	const terminal = `Microsoft.WindowsTerminal_1.25.3551.0_x64__8wekyb3d8bbwe`
	shared := []string{"CascadiaCode.ttf", "CascadiaCodeItalic.ttf", "CascadiaMono.ttf", "CascadiaMonoItalic.ttf"}
	var want []string
	for _, file := range shared {
		path := `C:\Program Files\WindowsApps\` + terminal + `\` + file
		set(`\`+terminal, file, path)
		want = append(want, path)
	}
	if err := win32.RegSetDWORD(win32.HKEY_CURRENT_USER, key, "Number", 1); err != nil {
		t.Fatal(err)
	}

	got := registryFonts(syscall.HKEY_CURRENT_USER, key, true)
	slices.Sort(got)
	want = append(want, `C:\fonts\one.ttf`, `two.ttf`)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := registryFonts(syscall.HKEY_CURRENT_USER, key+`\missing`, true); got != nil {
		t.Errorf("a missing key gave %q", got)
	}
}

// Preferred looks at what the last Scan() found, so Windows keeps it.
func TestScanKeptForPreferred(t *testing.T) {
	old := installed.Swap(nil)
	t.Cleanup(func() { installed.Store(old) })
	Scan()
	if installed.Load() == nil {
		t.Error("Scan() kept no index")
	}
}
