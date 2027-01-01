// Command check builds and vets packages for every platform in
// internal/platforms with CGO_ENABLED=0. go vet also type-checks the test
// files, so a test that does not compile somewhere fails too.
//
//	go run ./internal/platforms/check [packages]
//
// The default is ./... . It goes on after a failure and exits 1 at the end.
package main

import (
	"fmt"
	"os"
	"os/exec"

	"git.radon.win/radon/radgo/internal/platforms"
)

func main() {
	pkgs := os.Args[1:]
	if len(pkgs) == 0 {
		pkgs = []string{"./..."}
	}
	if !check(platforms.All, pkgs, run) {
		os.Exit(1)
	}
}

// check runs go build and go vet on pkgs for every platform and reports
// whether all of them passed.
func check(all []platforms.Platform, pkgs []string, run func(p platforms.Platform, args []string) error) bool {
	ok := true
	for _, p := range all {
		for _, step := range []string{"build", "vet"} {
			if err := run(p, append([]string{step}, pkgs...)); err != nil {
				fmt.Printf("FAIL %s go %s: %v\n", p, step, err)
				ok = false
				continue
			}
			fmt.Printf("ok   %s go %s\n", p, step)
		}
	}
	return ok
}

func run(p platforms.Platform, args []string) error {
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "GOOS="+p.OS, "GOARCH="+p.Arch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
