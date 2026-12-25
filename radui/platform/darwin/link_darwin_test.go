package darwin

import (
	"debug/macho"
	"os"
	"strings"
	"testing"
)

// Without this an app can't start in the App Sandbox. See the directive above
// Load.
func TestLinkedWithAppKit(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f, err := macho.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	libs, err := f.ImportedLibraries()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range libs {
		if strings.HasSuffix(l, "/AppKit") {
			return
		}
	}
	t.Errorf("the program is linked with %q only", libs)
}
