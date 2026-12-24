//go:build ignore

// build.go checks radui and builds and packages its Notes app with
// radlib/app/build. Run it from the radui folder:
//
//	go run build.go                           # check (gofmt, vet, test), then dist/notes
//	go run build.go -l                        # list steps and options
//	go run build.go -Dversion=0.2.0 package   # every package (see go run build.go -l)
//	go run build.go -n package                # show what would run
//
// -Dbundle also makes the .flatpak file (needs flatpak-builder and the
// runtime; -Dno-sandbox where bubblewrap cannot run). On a Mac,
// MAC_SIGN_IDENTITY signs the .app and MAC_NOTARY_PROFILE notarizes it.
//
// The version defaults to git describe. Output goes to dist/, cache keys
// to .build-cache/ (both ignored by git).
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
	var mac build.MacAppOptions
	if id := os.Getenv("MAC_SIGN_IDENTITY"); id != "" {
		mac.Sign = build.CodeSign(&build.CodeSignOptions{
			Identity: id, NotaryProfile: os.Getenv("MAC_NOTARY_PROFILE"),
		})
	}
	var bundle *build.FlatpakBundleOptions
	noSandbox := b.Bool("no-sandbox", false, "make the .flatpak without flatpak-builder")
	if b.Bool("bundle", false, "also make the .flatpak file") {
		bundle = &build.FlatpakBundleOptions{NoSandbox: noSandbox}
	}
	st := b.App(&build.AppSpec{
		App: pack.App{
			ID: "win.radon.Notes", Name: "Notes",
			Summary: "Write and organize Markdown notes",
			Description: `Notes keeps plain Markdown files in a folder and shows them in a
tree with full-text search, tabs, a live preview, syntax highlighting,
spell checking and PDF export.

It is built on radgo, in pure Go.`,
			Types: assoc.Types{Files: []assoc.FileType{
				{MIME: "text/markdown", Patterns: []string{"*.md", "*.markdown"}, UTI: "net.daringfireball.markdown"},
			}},
			Categories: []string{"Office", "TextEditor"},
			Keywords:   []string{"markdown", "notes", "notebook", "writing"},
			Category:   "public.app-category.productivity",
			Copyright:  "radon.win",
			Developer:  "radon.win",
			Homepage:   "https://git.radon.win/radon/radgo",
		},
		Main:          "./apps/notes",
		Icon:          brand.Icon,
		Build:         build.ExeOptions{Strip: true},
		MacApp:        mac,
		FlatpakBundle: bundle,
		Flatpak: build.FlatpakOptions{
			// The default notes folder is Documents/Notes; others are
			// picked with the portal's folder dialog.
			Permissions: append([]string{"--filesystem=xdg-documents"}, pack.FlatpakPermissions...),
		},
		Files: []string{"apps/notes/README.md", "../LICENSE", "../NOTICE"},
		// The setup program for Windows (experimental in app/build).
		WindowsInstaller: &build.WindowsInstallerOptions{},
		Release: &build.Release{
			Server: "https://git.radon.win",
			Repo:   "radon/radgo",
			// Not "v" + version: those tags are radgo's own releases.
			Tag:        "notes-v" + b.Version(),
			Prerelease: true,
			Token:      os.Getenv("RADON_GIT_TOKEN"),
		},
	})
	// Notes ships for the default targets only, but radui itself is
	// still vetted for 32-bit Linux and Windows, so int size, alignment
	// and 32-bit-only Win32 mistakes show up in check (and so before
	// release, which depends on it). Vet builds the packages for each
	// target first, so this is also the windows/386 build check (#85).
	vet386 := b.Vet("vet-386", &build.VetOptions{Targets: build.MustTargets("linux/386", "windows/386")}).
		Describe("go vet for linux/386 and windows/386")
	st.Check.DependOn(vet386)
	b.Main()
}
