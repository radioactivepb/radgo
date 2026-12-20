//go:build ignore

// build.go checks radui-go and builds and packages its Notes app with
// radlib-go's app/build. Run it from the repository root:
//
//	go run build.go                           # check (gofmt, vet, test), then dist/notes
//	go run build.go -l                        # list steps and options
//	go run build.go -Dversion=0.2.0 package   # Notes.app, AppImages, Flatpak manifest, archives
//	go run build.go -n package                # show what would run
//
// The version defaults to git describe (radui-go's own tags). Output goes
// to dist/, cache keys to .build-cache/ (both ignored by git).
package main

import (
	"os"

	"git.radon.win/radon/radgo/radlib/app/build"
	"git.radon.win/radon/radgo/radlib/app/pack"
	"git.radon.win/radon/radgo/radlib/sys/assoc"

	"git.radon.win/radon/radgo/radui/apps/notes/brand"
)

func main() {
	b := build.New(nil)
	st := b.App(&build.AppSpec{
		App: pack.App{
			ID: "win.radon.Notes", Name: "Notes",
			Summary: "Write and organize Markdown notes",
			Description: `Notes keeps plain Markdown files in a folder and shows them in a
tree with full-text search, tabs, a live preview, syntax highlighting,
spell checking and PDF export.

It is built on radui-go and radlib-go, in pure Go.`,
			Types: assoc.Types{Files: []assoc.FileType{
				{MIME: "text/markdown", Patterns: []string{"*.md", "*.markdown"}, UTI: "net.daringfireball.markdown"},
			}},
			Categories: []string{"Office", "TextEditor"},
			Keywords:   []string{"markdown", "notes", "notebook", "writing"},
			Category:   "public.app-category.productivity",
			Copyright:  "radon.win",
			Developer:  "radon.win",
			Homepage:   "https://git.radon.win/radon/radgo/radui",
		},
		Main:  "./apps/notes",
		Icon:  brand.Icon,
		Build: build.ExeOptions{Strip: true},
		Flatpak: build.FlatpakOptions{
			RuntimeVersion: "25.08",
			// The default notes folder is Documents/Notes; others are
			// picked with the portal's folder dialog.
			Permissions: append([]string{"--filesystem=xdg-documents"}, pack.FlatpakPermissions...),
		},
		Files: []string{"apps/notes/README.md"},
		Release: &build.ForgejoRelease{
			Server: "https://git.radon.win",
			Repo:   "radon/radui-go",
			// Not "v" + version: those tags are radui-go's own releases.
			Tag:        "notes-v" + b.Version(),
			Prerelease: true,
			Token:      os.Getenv("RADON_GIT_TOKEN"),
		},
	})
	// Notes ships for the default targets only, but radui-go itself is
	// still vetted for 32-bit Linux and Windows, so int size, alignment
	// and 32-bit-only Win32 mistakes show up in check (and so before
	// release, which depends on it). Vet builds the packages for each
	// target first, so this is also the windows/386 build check (#85).
	vet386 := b.Vet("vet-386", &build.VetOptions{Targets: build.MustTargets("linux/386", "windows/386")}).
		Describe("go vet for linux/386 and windows/386")
	st.Check.DependOn(vet386)
	b.Main()
}
