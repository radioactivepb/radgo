package notify

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
)

func TestIsActivation(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{ActivationArg}, false},
		{[]string{"pad.exe"}, false},
		{[]string{"pad.exe", ActivationArg, "-Embedding"}, true},
		{[]string{"pad.exe", "file.txt", ActivationArg}, false},
	} {
		if got := IsActivation(c.args); got != c.want {
			t.Errorf("IsActivation(%q) = %v", c.args, got)
		}
	}
}

func TestActivatorCLSID(t *testing.T) {
	a := activatorCLSID("org.example.Pad")
	// Fixed: an installed version's registration must be found by the next.
	if got, want := wincom.FormatGUID(a), "{0441ecf8-5306-8ecb-a75f-b3d05a9e3379}"; got != want {
		t.Errorf("CLSID %s, want %s", got, want)
	}
	if a == activatorCLSID("org.example.pad") {
		t.Error("two app IDs share a class")
	}
	if a.Data3>>12 != 8 || a.Data4[0]>>6 != 2 {
		t.Errorf("not a version 8 UUID: %s", wincom.FormatGUID(a))
	}
}

func TestTemporaryProgram(t *testing.T) {
	const tmp = `C:\Users\j\AppData\Local\Temp`
	for exe, want := range map[string]bool{
		`C:\Users\j\AppData\Local\Programs\Pad\Pad.exe`:             false,
		`C:\Users\j\AppData\Local\Temporary\Pad.exe`:                false,
		`c:\users\J\appdata\local\temp\Pad.exe`:                     true,
		`C:\Users\j\AppData\Local\Temp\go-build12\b001\exe\pad.exe`: true,
		`D:\cache\go-build\3a\3a90-d\pad.exe`:                       true,
		`C:\src\my-go-builder\pad.exe`:                              false,
	} {
		if got := temporaryProgram(exe, tmp); got != want {
			t.Errorf("temporaryProgram(%s) = %v", exe, got)
		}
	}
}
