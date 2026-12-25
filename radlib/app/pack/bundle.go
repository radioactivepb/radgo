package pack

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/plist"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

// App describes a program for every package this library makes.
type App struct {
	ID         string // CFBundleIdentifier, reverse DNS ("org.example.Notes")
	Name       string // the bundle name and the name shown to people
	Version    string // CFBundleShortVersionString ("1.2.0")
	Build      string // CFBundleVersion; empty means Version
	Executable string // path of the built program (darwin, thin or universal)
	// Icons are PNG files of square sizes 16 to 1024 pixels, or one .icns
	// file. PNGs are packed into an .icns; give at least 512 and 1024 for
	// a sharp icon on Retina screens.
	Icons     []string
	Copyright string // NSHumanReadableCopyright
	// Category is the App Store category
	// ("public.app-category.productivity"), LSApplicationCategoryType.
	Category string
	MinOS    string // LSMinimumSystemVersion; empty means "11.0"
	// Agent makes a menu-bar-only app with no Dock icon or menu bar
	// (LSUIElement), as tray apps usually want.
	Agent bool
	// Types are the URL schemes and file types the app opens: the same
	// value the program passes to assoc.RegisterContext on Linux. A file type
	// with Patterns and a UTI under the app's own domain (the ID without
	// its last part: "org.example." for "org.example.Notes") is declared
	// as the app's own type; one with another non-system UTI, such as
	// "net.daringfireball.markdown", is declared as imported, so macOS
	// knows it even if no other app defines it.
	Types assoc.Types
	// Resources are extra files copied into Contents/Resources, keyed by
	// their path there. A value may be a folder: every file in it is
	// copied under the key, at the same path below it (not .git, nor
	// links to folders).
	Resources map[string]string
	// LinuxFiles are extra files for the AppImage and the Flatpak, keyed
	// by their slash path under /usr in an AppImage and /app in a
	// Flatpak ("share/licenses/org.example.Notes/LICENSE"). A value may
	// be a folder, as in Resources. A file under bin/ is executable. One
	// with the path of a file the package writes itself
	// (share/applications/ID.desktop) replaces it.
	LinuxFiles map[string]string
	// Programs are further programs shipped beside the main one, such as
	// a command-line tool: paths of built files, copied under their own
	// names into Contents/MacOS of a .app, and into usr/bin (app/bin) of
	// an AppImage and a Flatpak. Each must be a build for the same
	// platform as the program, and no two programs may have the same
	// file name, the case of letters aside. AppImageOptions and
	// FlatpakOptions name another main program but no other Programs, so
	// a build script for several systems sets this for each.
	Programs []string
	// SVGIcon is an SVG drawing of the icon, installed beside the PNG
	// Icons as the scalable icon of an AppImage and a Flatpak. Linux only.
	SVGIcon string
	// GenericName says what kind of program it is ("Terminal"), for the
	// desktop entry.
	GenericName string
	// DesktopKeys are more keys for the desktop entry, such as "TryExec"
	// or "X-KDE-AuthorizeAction". They replace the generated ones, Exec
	// too.
	DesktopKeys map[string]string
	// Actions are what a menu or task bar offers besides starting the
	// program ("New Window"), on Linux.
	Actions []DesktopAction
	// Linux and AppStream details (Freedesktop desktop entry and
	// metainfo, used by AppImage and Flatpak).
	Summary     string   // one line: desktop Comment and AppStream summary
	Description string   // AppStream description; paragraphs separated by blank lines
	Categories  []string // desktop categories ("Office", "TextEditor")
	Keywords    []string // extra search words
	Homepage    string   // project web site
	BugTracker  string   // where to report bugs
	License     string   // SPDX expression for the program ("MIT", "GPL-3.0-or-later")
	Developer   string   // person or organization shown in software centres
	Screenshots []string // image URLs, the first is the default
	ReleaseDate time.Time
	Terminal    bool // a command-line program

	// AdHocSign makes Bundle seal the .app and sign it ad hoc, on any
	// system, as "codesign --sign -" does. macOS treats such a bundle as
	// an app with an identity of its own, which it wants before it shows
	// the app's notifications; without it only the program carries a
	// signature, and only when the Go linker gave it one (arm64). The
	// signature names no signer, so Gatekeeper treats a downloaded app as
	// it would without. Each architecture of a universal Executable is
	// signed. To sign such a bundle again with a Developer ID, give
	// codesign --force, as app/build's CodeSign does.
	//
	// It covers a program and files in Contents/Resources only. Bundle
	// returns an error for Programs, for .lproj folders in Resources and
	// for resource names that hold '<', '>', '&' or control characters.
	//
	// Experimental: new in 0.7.
	AdHocSign bool
	// Plist holds extra Info.plist keys; they override the generated ones
	// (for example NSMicrophoneUsageDescription).
	Plist map[string]any
}

func (a *App) check() error {
	if a.ID == "" || a.Name == "" || a.Executable == "" {
		return errors.New("pack: App needs ID, Name and Executable")
	}
	// The ID and Name become file names; a separator in either would put
	// files outside the package.
	if !validID(a.ID) {
		return fmt.Errorf("pack: App.ID %q is not a reverse-DNS name (letters, digits, '-' and '_' between dots)", a.ID)
	}
	if strings.ContainsAny(a.Name, "/\\\x00") {
		return errors.New("pack: App.Name must not contain '/', '\\' or NUL")
	}
	// The ID names a group of the desktop entry, and is one item of a list
	// there.
	seen := map[string]bool{}
	for _, act := range a.Actions {
		if !validActionID(act.ID) || seen[act.ID] {
			return fmt.Errorf("pack: App.Actions: ID %q: it must be letters, digits and '-', and no two the same", act.ID)
		}
		seen[act.ID] = true
		if act.Name == "" {
			return fmt.Errorf("pack: App.Actions: action %q has no Name", act.ID)
		}
	}
	// They end up side by side in one folder; see checkProgram for case.
	names := map[string]bool{}
	for _, src := range a.Programs {
		name := strings.ToLower(filepath.Base(src))
		if names[name] {
			return fmt.Errorf("pack: App.Programs: two programs are named %s", filepath.Base(src))
		}
		names[name] = true
	}
	return nil
}

func validActionID(id string) bool {
	for _, c := range id {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-') {
			return false
		}
	}
	return id != ""
}

// validID reports whether id is two or more dot-separated parts of ASCII
// letters, digits, '-' and '_'.
func validID(id string) bool {
	parts := strings.Split(id, ".")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, c := range p {
			if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

// checkProgram reports a further program that would replace the main one,
// whose file name is main. File names on macOS differ in more than case.
func (a *App) checkProgram(src, main string) error {
	if strings.EqualFold(filepath.Base(src), main) {
		return fmt.Errorf("pack: program %s has the name of the main program", src)
	}
	return nil
}

// exeName is the file name inside Contents/MacOS.
func (a *App) exeName() string { return filepath.Base(a.Executable) }

// DesktopAction is one entry of App.Actions. Each needs a Name and an ID
// of its own.
type DesktopAction struct {
	ID   string   // letters, digits and "-" ("new-window")
	Name string   // shown to people ("New Window")
	Args []string // arguments the program is started with
}

// InfoPlist returns the Info.plist keys Bundle writes.
func (a *App) InfoPlist() map[string]any {
	build := a.Build
	if build == "" {
		build = a.Version
	}
	minOS := a.MinOS
	if minOS == "" {
		minOS = "11.0"
	}
	p := map[string]any{
		"CFBundleDevelopmentRegion":            "en",
		"CFBundleExecutable":                   a.exeName(),
		"CFBundleIdentifier":                   a.ID,
		"CFBundleInfoDictionaryVersion":        "6.0",
		"CFBundleName":                         a.Name,
		"CFBundleDisplayName":                  a.Name,
		"CFBundlePackageType":                  "APPL",
		"LSMinimumSystemVersion":               minOS,
		"NSHighResolutionCapable":              true,
		"NSSupportsAutomaticGraphicsSwitching": true,
	}
	if a.Version != "" {
		p["CFBundleShortVersionString"] = a.Version
	}
	if build != "" {
		p["CFBundleVersion"] = build
	}
	if len(a.Icons) > 0 {
		p["CFBundleIconFile"] = "AppIcon"
	}
	if a.Copyright != "" {
		p["NSHumanReadableCopyright"] = a.Copyright
	}
	if a.Category != "" {
		p["LSApplicationCategoryType"] = a.Category
	}
	if a.Agent {
		p["LSUIElement"] = true
	}
	if len(a.Types.Schemes) > 0 {
		p["CFBundleURLTypes"] = []any{map[string]any{
			"CFBundleURLName":    a.ID,
			"CFBundleURLSchemes": toAny(a.Types.Schemes),
		}}
	}
	var docs, exported, imported []any
	domain := a.ID
	if i := strings.LastIndexByte(domain, '.'); i >= 0 {
		domain = domain[:i+1]
	}
	for _, t := range a.Types.Files {
		uti := t.UTI
		declare := uti != "" && !strings.HasPrefix(uti, "public.") && !strings.HasPrefix(uti, "com.apple.") && len(extensions(t.Patterns)) > 0
		own := declare && strings.HasPrefix(uti, domain)
		d := map[string]any{"CFBundleTypeRole": "Editor"}
		if t.Description != "" {
			d["CFBundleTypeName"] = t.Description
		} else {
			d["CFBundleTypeName"] = firstNonEmpty(uti, t.MIME)
		}
		if uti != "" {
			d["LSItemContentTypes"] = []any{uti}
		} else if exts := extensions(t.Patterns); len(exts) > 0 {
			d["CFBundleTypeExtensions"] = toAny(exts)
		}
		if t.MIME != "" && uti == "" {
			d["CFBundleTypeMIMETypes"] = []any{t.MIME}
		}
		d["LSHandlerRank"] = "Default"
		if declare {
			tags := map[string]any{"public.filename-extension": toAny(extensions(t.Patterns))}
			if t.MIME != "" {
				tags["public.mime-type"] = []any{t.MIME}
			}
			decl := map[string]any{
				"UTTypeIdentifier":       uti,
				"UTTypeDescription":      firstNonEmpty(t.Description, uti),
				"UTTypeConformsTo":       []any{"public.data"},
				"UTTypeTagSpecification": tags,
			}
			if own {
				d["LSHandlerRank"] = "Owner"
				exported = append(exported, decl)
			} else {
				imported = append(imported, decl)
			}
		}
		docs = append(docs, d)
	}
	if len(docs) > 0 {
		p["CFBundleDocumentTypes"] = docs
	}
	if len(exported) > 0 {
		p["UTExportedTypeDeclarations"] = exported
	}
	if len(imported) > 0 {
		p["UTImportedTypeDeclarations"] = imported
	}
	for k, v := range a.Plist {
		p[k] = v
	}
	return p
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// extensions turns "*.md" patterns into "md".
func extensions(patterns []string) []string {
	var out []string
	for _, p := range patterns {
		if e, ok := strings.CutPrefix(p, "*."); ok && !strings.ContainsAny(e, "*?[") {
			out = append(out, e)
		}
	}
	return out
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// Bundle writes Name.app into dir, replacing an existing one, and returns
// its path. On Windows, whose files have no executable bit, the program in
// the bundle is not executable once the folder is copied to a Mac; build
// bundles on macOS or Linux, or set the mode when archiving the folder.
func (a *App) Bundle(dir string) (string, error) {
	if err := a.check(); err != nil {
		return "", err
	}
	final := filepath.Join(dir, a.Name+".app")
	tmp := filepath.Join(dir, "."+a.Name+".app.tmp")
	os.RemoveAll(tmp)
	if err := a.write(tmp); err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	if err := os.RemoveAll(final); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, final); err != nil {
		return "", err
	}
	return final, nil
}

func (a *App) write(root string) error {
	if a.AdHocSign && len(a.Programs) > 0 {
		return errors.New("pack: AdHocSign: Programs are not supported: they would need signatures of their own")
	}
	contents := filepath.Join(root, "Contents")
	res := filepath.Join(contents, "Resources")
	for _, d := range []string{filepath.Join(contents, "MacOS"), res} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := copyFile(filepath.Join(contents, "MacOS", a.exeName()), a.Executable, 0o755); err != nil {
		return err
	}
	info, err := plist.Marshal(a.InfoPlist(), plist.XML)
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(contents, "Info.plist"), info, 0o644); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(contents, "PkgInfo"), []byte("APPL????"), 0o644); err != nil {
		return err
	}
	for _, src := range a.Programs {
		if err := a.checkProgram(src, a.exeName()); err != nil {
			return err
		}
		if err := copyFile(filepath.Join(contents, "MacOS", filepath.Base(src)), src, 0o755); err != nil {
			return err
		}
	}
	if len(a.Icons) > 0 {
		icns := filepath.Join(res, "AppIcon.icns")
		if len(a.Icons) == 1 && strings.EqualFold(filepath.Ext(a.Icons[0]), ".icns") {
			err = copyFile(icns, a.Icons[0], 0o644)
		} else {
			err = writeICNSFile(icns, a.Icons)
		}
		if err != nil {
			return err
		}
	}
	// In order, so that a file named under a folder's key replaces the
	// folder's every time.
	for _, dst := range slices.Sorted(maps.Keys(a.Resources)) {
		if !filepath.IsLocal(dst) {
			return fmt.Errorf("pack: resource path %q leaves Contents/Resources", dst)
		}
		files, err := sourceFiles(a.Resources[dst])
		if err != nil {
			return err
		}
		for _, f := range files {
			p := filepath.Join(res, dst, filepath.FromSlash(f.rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := copyFile(p, f.path, 0o644); err != nil {
				return err
			}
		}
	}
	if a.AdHocSign {
		id, ok := a.InfoPlist()["CFBundleIdentifier"].(string)
		if !ok {
			return errors.New("pack: AdHocSign: CFBundleIdentifier is not a string")
		}
		if err := adHocSign(contents, a.exeName(), id); err != nil {
			return err
		}
	}
	return fixDirs(root)
}

func writeICNSFile(dst string, pngs []string) error {
	var imgs [][]byte
	for _, p := range pngs {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		imgs = append(imgs, b)
	}
	b, err := ICNS(imgs...)
	if err != nil {
		return err
	}
	return writeFile(dst, b, 0o644)
}

// The files and directories of a package get fixed permissions (0755
// for directories and programs, 0644 for the rest) whatever the umask of
// the build, so that a package built under umask 077 is not unreadable
// to everyone but root once installed, and builds are reproducible.

// writeFile writes b to a new file p with exactly mode.
func writeFile(p string, b []byte, mode os.FileMode) error {
	if err := os.WriteFile(p, b, mode); err != nil {
		return err
	}
	return os.Chmod(p, mode)
}

// copyFile copies src to dst, which gets exactly mode.
func copyFile(dst, src string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Chmod(mode); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// fixDirs sets every directory under root, and root, to 0755.
func fixDirs(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(p, 0o755)
		}
		return nil
	})
}
