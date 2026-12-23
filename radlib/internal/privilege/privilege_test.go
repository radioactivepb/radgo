package privilege

import (
	"os"
	"runtime"
	"testing"
)

func TestIsHelper(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"pad"}, false},
		{[]string{"pad", HelperArg}, true},
		{[]string{"pad", HelperArg, "x"}, true},
		{[]string{"pad", "-v", HelperArg}, false},
		{[]string{"pad", HelperArg + "x"}, false},
	} {
		if got := IsHelper(tt.args); got != tt.want {
			t.Errorf("IsHelper(%q) = %v", tt.args, got)
		}
	}
	if HelperMode() {
		t.Error("the test binary is in helper mode")
	}
}

func TestElevated(t *testing.T) {
	got := Elevated()
	if runtime.GOOS != "windows" && got != (os.Geteuid() == 0) {
		t.Errorf("Elevated() = %v, euid %d", got, os.Geteuid())
	}
	t.Logf("Elevated() = %v", got)
}
