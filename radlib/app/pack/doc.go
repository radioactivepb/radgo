// Package pack builds distributable application packages from Go
// programs: macOS .app bundles (with Info.plist, icons, URL schemes and
// document types), universal macOS binaries and .icns icons, AppImages,
// and Flatpak manifests, plus the Freedesktop desktop entry and AppStream
// metainfo they carry. It runs on any OS, so one CI machine can build
// every package.
//
// One App value describes the program for all of them.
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
// merge them with Universal first.
//
// Signing. A bundle must be signed before macOS treats it as an app: the
// signature the Go linker puts in an arm64 program covers neither
// Info.plist nor the resources, and macOS refuses, for one, the
// notifications of such a bundle. App.AdHocSign signs it ad hoc on any
// system, which is enough to run it. Distributing outside the App Store
// also needs a Developer ID signature and notarization (codesign and
// notarytool, on a Mac), done after Bundle.
//
// The URL schemes and document types written here are what sys/assoc
// reads at run time on macOS.
//
// Linux. AppImage writes a single-file AppImage: the AppImage type 2
// runtime (downloaded once from
// https://github.com/AppImage/type2-runtime/releases) followed by a
// SquashFS image (archive/squashfs) of an AppDir with the program,
// desktop entry, icons, metainfo and MIME types. Its AppRun is a /bin/sh
// script, so that the program runs under its own name:
//
//	err := app.AppImage("dist/Notes-x86_64.AppImage", &pack.AppImageOptions{
//		Runtime:    "tools/runtime-x86_64",
//		Executable: "build/notes-linux-amd64",
//	})
//
// AppImageFromDir packs an AppDir that another tool filled, such as one
// with the shared libraries of a C++ program. InstallTree writes the
// same layout below a prefix, for installing without a package.
//
// Flatpak writes a flatpak-builder manifest and the files it installs,
// for a prebuilt binary; flatpak-builder then builds, installs or exports
// it. AppImages update themselves with app/update (or AppImageUpdate,
// through UpdateInfo); Flatpaks update through Flatpak.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package pack
