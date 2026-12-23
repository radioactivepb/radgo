package install

import (
	"context"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// What a new version does not say any more leaves the "Installed apps"
// entry.
func TestWindowsEmptyValues(t *testing.T) {
	winSetup(t)
	ctx := context.Background()
	opt := &Options{App: App{ID: testID, Name: "Pad", Version: "1.0", Publisher: "Example", Homepage: "https://example.org"}}
	key := uninstallKey(testID)
	for range 2 {
		for _, name := range []string{"DisplayVersion", "Publisher", "URLInfoAbout"} {
			_, err := win32.RegString(win32.HKEY_CURRENT_USER, key, name)
			if err == nil {
				t.Errorf("%s is there", name)
			}
		}
		if _, err := Install(ctx, opt); err != nil {
			t.Fatal(err)
		}
		if v, err := win32.RegString(win32.HKEY_CURRENT_USER, key, "URLInfoAbout"); err != nil || v != opt.App.Homepage {
			t.Errorf("URLInfoAbout = %q, %v", v, err)
		}
		for range 2 { // the second time, there is nothing to delete
			if _, err := Install(ctx, &Options{App: App{ID: testID, Name: "Pad"}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, name := range []string{"DisplayVersion", "Publisher", "URLInfoAbout"} {
		if v, err := win32.RegString(win32.HKEY_CURRENT_USER, key, name); err == nil {
			t.Errorf("%s is still %q", name, v)
		}
	}
	if v, err := win32.RegString(win32.HKEY_CURRENT_USER, key, "DisplayName"); err != nil || v != "Pad" {
		t.Errorf("DisplayName = %q, %v", v, err)
	}
}
