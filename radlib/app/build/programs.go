package build

import (
	"fmt"
	"slices"
	"strings"
)

// Program is a further program that ships with an app, such as a
// command-line tool beside a window program (see [AppSpec.Programs]).
type Program struct {
	// Name is the program's file name, without ".exe", spaces or slashes.
	// Required.
	Name string
	// Main is its main package. Required.
	Main string
	// GUI links it for Windows without a console window
	// (ExeOptions.GUI). The zero value makes a command-line program.
	GUI bool
	// Dir is the folder of the module Main belongs to, as
	// ExeOptions.Dir. Empty means AppSpec.Build.Dir, and "." the project
	// root. The check steps of App do not vet or test a module of its
	// own: add such steps with VetOptions.Dir and TestOptions.Dir.
	//
	// Experimental: new in 1.4.
	Dir string
	// OS limits it to one operating system, a GOOS value such as "darwin":
	// then it is built only for the targets with that one and ships in
	// their packages alone. Empty means all targets.
	//
	// Experimental: new in 1.4.
	OS string
}

// systems are the GOOS values of Go 1.26, to tell a program for a system that
// the app isn't built for from a mistake such as "macos".
var systems = []string{"aix", "android", "darwin", "dragonfly", "freebsd", "illumos", "ios", "js", "linux", "netbsd", "openbsd", "plan9", "solaris", "wasip1", "windows"}

// targets returns those of ts that the program is built for.
func (p Program) targets(ts []Target) []Target {
	if p.OS == "" {
		return ts
	}
	return slices.DeleteFunc(slices.Clone(ts), func(t Target) bool { return t.OS != p.OS })
}

// checkPrograms panics unless each of steps is an Exe step whose program
// has a name of its own: not that of the main program exe, and not one
// of taken. File names are compared without case, as Windows and macOS
// do.
func checkPrograms(what string, exe *Step, steps []*Step, taken ...string) {
	seen := map[string]bool{}
	if exe != nil {
		seen[strings.ToLower(mustExe(exe, what).name)] = true
	}
	for _, n := range taken {
		seen[strings.ToLower(n)] = true
	}
	for _, p := range steps {
		name := mustExe(p, what).name
		if seen[strings.ToLower(name)] {
			panic(fmt.Sprintf("build: %s: two files are named %s", what, name))
		}
		seen[strings.ToLower(name)] = true
	}
}

// binaries returns the programs of steps as built for t, panicking if
// one is not built for it: the package would be short of a program. One that
// Program.OS limits to another system is left out.
func binaries(what string, steps []*Step, t Target) []string {
	var out []string
	for _, p := range steps {
		if p.exe != nil && p.exe.os != "" && p.exe.os != t.OS {
			continue
		}
		bin := p.Binary(t)
		if bin == "" {
			panic(fmt.Sprintf("build: %s needs %s built for %s", what, p.name, t))
		}
		out = append(out, bin)
	}
	return out
}

// forOS returns the steps whose programs ship on a system.
func forOS(steps []*Step, os string) []*Step {
	return slices.DeleteFunc(slices.Clone(steps), func(s *Step) bool { return s.exe.os != "" && s.exe.os != os })
}

// programSteps returns a copy of steps.
func programSteps(steps []*Step) []*Step { return slices.Clone(steps) }
