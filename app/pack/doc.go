// Package pack builds distributable application packages from Go
// programs: macOS .app bundles (with Info.plist, icons, URL schemes and
// document types), universal macOS binaries, and .icns icon files. It runs
// on any OS, so a Linux CI machine can build the macOS bundle.
//
//	app := &pack.App{
//		ID:         "org.example.Notes",
//		Name:       "Notes",
//		Version:    "1.2.0",
//		Executable: "build/notes-universal",
//		Icons:      []string{"icon-256.png", "icon-512.png", "icon-1024.png"},
//		Types: assoc.Types{
//			Schemes: []string{"notes"},
//			Files:   []assoc.FileType{{MIME: "text/markdown", Patterns: []string{"*.md"}, UTI: "net.daringfireball.markdown"}},
//		},
//	}
//	bundle, err := app.Bundle("dist") // dist/Notes.app
//
// Build both architectures with GOOS=darwin GOARCH=amd64 and arm64 and
// merge them with Universal first. The Go linker ad-hoc signs darwin
// binaries, which is enough to run them locally; distributing outside
// the App Store also needs a Developer ID signature and notarization
// (codesign and notarytool, on a Mac), done after Bundle.
//
// The URL schemes and document types written here are what sys/assoc
// reads at run time on macOS.
package pack
