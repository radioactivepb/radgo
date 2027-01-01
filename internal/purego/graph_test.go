// Package purego checks the production module in the existing internal tests.
package purego

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Check the root module in isolation. A developer's go.work, vendor tree or
// populated module cache must not make a missing dependency look local.
// Separate modules (interop fixtures and smoke helpers) are not shipped.
func checkGraph(dir string) error {
	run := func(args ...string) ([]byte, error) {
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local",
			"GOPROXY=off", "GOSUMDB=off", "GONOPROXY=none", "CGO_ENABLED=0")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("go %s: %w\n%s", args[0], err, out)
		}
		return out, nil
	}
	// Catch even unused and locally replaced requirements, before loading
	// packages. go mod edit -json reads go.mod without resolving modules.
	data, err := run("mod", "edit", "-json")
	if err != nil {
		return err
	}
	var mod struct{ Require []struct{ Path string } }
	if err := json.Unmarshal(data, &mod); err != nil {
		return err
	}
	if len(mod.Require) != 0 {
		return fmt.Errorf("unexpected requirement %s", mod.Require[0].Path)
	}
	const format = "{{if not .Standard}}{{if not (and .Module .Module.Main)}}{{.ImportPath}}{{end}}{{end}}"
	out, err := run("list", "-deps", "-buildvcs=false", "-mod=readonly", "-f", format, "./...")
	if err != nil {
		return err
	}
	if extra := strings.TrimSpace(string(out)); extra != "" {
		return fmt.Errorf("outside the standard library and main module: %s", extra)
	}
	return nil
}

func TestProductionGraph(t *testing.T) {
	if err := checkGraph(filepath.Join("..", "..")); err != nil {
		t.Fatal(err)
	}
}

func TestGraphFixtures(t *testing.T) {
	for _, tc := range []struct{ name, extra, source, want string }{
		{"standard", "", "import _ \"fmt\"", ""},
		{"unused", "require example.invalid/lib v1.0.0\n", "", "unexpected requirement example.invalid/lib"},
		{"external", "", "import _ \"example.invalid/lib\"", "example.invalid/lib"},
		{"requires_cgo", "", "import _ \"example.invalid/app/native\"", "example.invalid/app/native"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(path, content string) {
				if err := os.WriteFile(filepath.Join(dir, path), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write("go.mod", "module example.invalid/app\n\ngo 1.24\n"+tc.extra)
			write("app.go", "package app\n"+tc.source+"\n")
			if tc.name == "requires_cgo" {
				if err := os.Mkdir(filepath.Join(dir, "native"), 0700); err != nil {
					t.Fatal(err)
				}
				write("native/native.go", "package native\nimport \"C\"\n")
			}
			err := checkGraph(dir)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("checkGraph = %v, want %q", err, tc.want)
			}
		})
	}
}
