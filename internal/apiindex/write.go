package main

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/internal/platforms"
)

const (
	indexFile  = "docs/api/packages.md"
	symbolsDir = "docs/api/symbols"
	llmsFile   = "llms.txt"
)

const generated = "Generated from the source by `go run ./internal/apiindex`. Do not edit."

// on names the platforms of m, or "" for all of them. An OS with all its
// architectures is named alone.
func on(m mask) string {
	if m == 1<<len(platforms.All)-1 {
		return ""
	}
	have, all := map[string][]string{}, map[string]int{}
	var order []string
	for i, p := range platforms.All {
		if all[p.OS] == 0 {
			order = append(order, p.OS)
		}
		all[p.OS]++
		if m&(1<<i) != 0 {
			have[p.OS] = append(have[p.OS], p.Arch)
		}
	}
	var out []string
	for _, os := range order {
		switch len(have[os]) {
		case 0:
		case all[os]:
			out = append(out, os)
		default:
			for _, a := range have[os] {
				out = append(out, os+"/"+a)
			}
		}
	}
	return strings.Join(out, " ")
}

// line is a symbol as the symbol files and the search print it.
func line(p *pkg, s *symbol) string {
	l := s.Sig
	if o := on(s.On); o != "" && s.On != p.On {
		l += "  [" + o + "]"
	}
	if s.Experimental && !p.experimental() {
		l += "  (experimental)"
	}
	if s.Deprecated {
		l += "  (deprecated)"
	}
	return l
}

// symbolFile is the file that lists a package: one for each domain folder.
func symbolFile(pkgPath string) string {
	parts := strings.SplitN(pkgPath, "/", 3)
	if len(parts) > 2 {
		parts = parts[:2]
	}
	return symbolsDir + "/" + strings.Join(parts, "-") + ".txt"
}

// render returns every generated file, by its path from the module root.
func render(pkgs []*pkg) map[string]string {
	files := map[string]*strings.Builder{}
	file := func(name string) *strings.Builder {
		if files[name] == nil {
			files[name] = &strings.Builder{}
		}
		return files[name]
	}

	index := file(indexFile)
	fmt.Fprintf(index, "# radgo packages\n\n%s\n\n", generated)
	index.WriteString("One line for each public package: what it does, and where it exists when that is not every build target of [SUPPORT.md](../../SUPPORT.md). " +
		"A package or name on a platform compiles there; its documentation says what works. " +
		"The names and signatures are in the file each heading links to.\n")
	last := ""
	for _, p := range pkgs {
		name := symbolFile(p.Path)
		if name != last {
			last = name
			short := strings.TrimPrefix(name, "docs/api/")
			title := strings.TrimSuffix(strings.TrimPrefix(short, "symbols/"), ".txt")
			fmt.Fprintf(index, "\n## [%s](%s)\n\n", strings.Replace(title, "-", "/", 1), short)
			fmt.Fprintf(file(name), "# %s\n# A line in brackets exists only there. Package paths are below the module root.\n", generated)
		}
		var notes []string
		if p.experimental() {
			notes = append(notes, "experimental")
		}
		if o := on(p.On); o != "" {
			notes = append(notes, o+" only")
		}
		note := ""
		if len(notes) > 0 {
			note = " (" + strings.Join(notes, "; ") + ")"
		}
		fmt.Fprintf(index, "- `%s`%s: %s\n", p.Path, note, markdown(p.Synopsis))

		b := file(name)
		fmt.Fprintf(b, "\n== %s%s\n", p.Path, note)
		for _, s := range p.Symbols {
			b.WriteString(line(p, s) + "\n")
		}
	}

	llms := file(llmsFile)
	fmt.Fprintf(llms, `# radgo

> Pure Go libraries for desktop programs: radlib (formats, networking, system
> integration, media) and radui (windows, drawing, widgets). Module
> git.radon.win/radon/radgo, no cgo, no dependencies outside the standard
> library. Linux, macOS and Windows.

%s

To find an API, search instead of reading the indexes:

    go run ./internal/apiindex -q "play sound"

Then read the whole documentation of what it finds:

    go doc ./radlib/sys/sound
    go doc ./radlib/sys/sound Player

## Docs

- [Packages](%s): one line for each of the %d public packages
- [API rules](API.md): conventions and the compatibility promise
- [Platforms](SUPPORT.md): what is supported and tested
- [RadLib](radlib/README.md): the guide to radlib
- [RadUI](radui/README.md): the guide to radui

## Symbols

Names and signatures, one file for each folder. They are large; search them
or read one.

`, generated, indexFile, len(pkgs))
	done := map[string]bool{}
	for _, p := range pkgs {
		if name := symbolFile(p.Path); !done[name] {
			done[name] = true
			fmt.Fprintf(llms, "- %s\n", name)
		}
	}

	out := map[string]string{}
	for name, b := range files {
		out[name] = b.String()
	}
	return out
}

// markdown keeps a synopsis from turning into markup.
var markdown = strings.NewReplacer("<", `\<`, "*", `\*`, "_", `\_`, "$", `\$`).Replace
