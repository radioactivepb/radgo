//go:build linux && 386 && !dynlink386

package run386_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// defaultLoader is the PT_INTERP Go's linker writes for linux/386.
const defaultLoader = "/lib/ld-linux.so.2"

// extraTags is set by build-tagged files to the tags the child needs too.
var extraTags []string

func TestDynlink386(t *testing.T) {
	loader := defaultLoader
	if v := os.Getenv("RADLIB_386_LOADER"); v != "" {
		loader = v
	}
	if _, err := os.Stat(loader); err != nil {
		msg := "sys/ffi/dynlink linux/386 tests not run: no i386 loader at " + loader +
			", so their test binary cannot start. Install 32-bit glibc 2.34 or later" +
			" (Debian/Ubuntu: dpkg --add-architecture i386 && apt-get update && apt-get install libc6:i386)" +
			" or set RADLIB_386_LOADER to an i386 ld-linux.so.2"
		if os.Getenv("RADLIB_REQUIRE_386_GLIBC") != "" {
			t.Fatal(msg)
		}
		t.Skip(msg)
	}
	gobin, err := exec.LookPath("go") // go test puts its own GOROOT/bin first in PATH
	if err != nil {
		t.Skip("no go command")
	}
	args := []string{"test", "-count=1", "-tags=" + strings.Join(append([]string{"dynlink386"}, extraTags...), ",")}
	if loader != defaultLoader {
		args = append(args, "-ldflags=-I "+loader)
	}
	if testing.Short() {
		args = append(args, "-short")
	}
	if testing.Verbose() {
		args = append(args, "-v")
	}
	if d, ok := t.Deadline(); ok {
		// Leave this test time to report the child's output.
		args = append(args, "-timeout="+(time.Until(d)*9/10).Round(time.Second).String())
	}
	args = append(args, ".")
	cmd := exec.Command(gobin, args...)
	cmd.Dir = "../.." // sys/ffi/dynlink
	cmd.Env = append(cmd.Environ(), "GOARCH=386")
	t.Logf("%s %s (in sys/ffi/dynlink)", gobin, strings.Join(args, " "))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if testing.Verbose() {
		t.Logf("%s", out)
	}
}
