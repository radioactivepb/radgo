//go:build linux && amd64

package dynlink_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// allowedImporters may link dynlink: the shim itself and its own test
// programs. GPU packages join this list when they exist.
var allowedImporters = []string{
	"git.radon.win/radon/radlib-go/v2/sys/ffi/dynlink",
}

// TestOnlyGPUImportersLinkDynlink checks with go list -deps that no other
// package of the module links the shim on Linux, so everything else stays
// static and cgo-free.
func TestOnlyGPUImportersLinkDynlink(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	// The shim is live on amd64, arm64 and 386; check each, so a package
	// that imports it from an arch-specific file is caught too.
	n := 0
	for _, arch := range []string{"amd64", "arm64", "386"} {
		cmd := exec.Command(gobin, "list", "-deps=false", "-f", `{{.ImportPath}} {{join .Deps " "}}`, "./...")
		cmd.Dir = root
		cmd.Env = append(cmd.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOFLAGS=-mod=mod")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list (%s): %v", arch, err)
		}
		const shim = "git.radon.win/radon/radlib-go/v2/sys/ffi/dynlink"
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			pkg, deps, _ := strings.Cut(line, " ")
			n++
			if !strings.Contains(" "+deps+" ", " "+shim+" ") {
				continue
			}
			ok := false
			for _, a := range allowedImporters {
				ok = ok || pkg == a || strings.HasPrefix(pkg, a+"/")
			}
			if !ok {
				t.Errorf("%s links sys/ffi/dynlink on linux/%s; only GPU packages may", pkg, arch)
			}
		}
	}
	t.Logf("%d packages checked", n)
}
