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
	set(`\Some.Package_1.0_x64__abc`, "Shared (TrueType)", `C:\Program Files\WindowsApps\Some.Package\Shared Font.ttf`)
	if err := win32.RegSetDWORD(win32.HKEY_CURRENT_USER, key, "Number", 1); err != nil {
		t.Fatal(err)
	}

	got := registryFonts(syscall.HKEY_CURRENT_USER, key, true)
	slices.Sort(got)
	want := []string{`C:\Program Files\WindowsApps\Some.Package\Shared Font.ttf`, `C:\fonts\one.ttf`, `two.ttf`}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := registryFonts(syscall.HKEY_CURRENT_USER, key+`\missing`, true); got != nil {
		t.Errorf("a missing key gave %q", got)
	}
}
