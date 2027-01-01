package pack

import (
	"bytes"
	"debug/elf"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/archive/squashfs"
	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
	"git.radon.win/radon/radgo/radlib/internal/flatpakrt"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

// DesktopEntry returns the app's desktop entry, named ID + ".desktop" when
// installed. exe is the command it runs.
func (a *App) DesktopEntry(exe string) *desktopentry.Entry {
	e := &desktopentry.Entry{
		Type:       "Application",
		Name:       a.Name,
		Comment:    a.Summary,
		Icon:       a.ID,
		Terminal:   a.Terminal,
		Categories: a.Categories,
		Keywords:   a.Keywords,
	}
	if len(e.Categories) == 0 {
		e.Categories = []string{"Utility"}
	}
	field := ""
	for _, s := range a.Types.Schemes {
		e.MimeType = append(e.MimeType, "x-scheme-handler/"+s)
		field = " %U"
	}
	for _, t := range a.Types.Files {
		if t.MIME != "" && !slices.Contains(e.MimeType, t.MIME) {
			e.MimeType = append(e.MimeType, t.MIME)
		}
		if field == "" {
			field = " %F"
		}
	}
	e.Exec = desktopentry.QuoteArgs([]string{exe}) + field
	e.GenericName = a.GenericName
	e.Extra = maps.Clone(a.DesktopKeys)
	for _, act := range a.Actions {
		e.Actions = append(e.Actions, desktopentry.Action{
			ID: act.ID, Name: act.Name, Exec: desktopentry.QuoteArgs(append([]string{exe}, act.Args...)),
		})
	}
	if !a.Terminal {
		e.StartupNotify = true
		e.StartupWMClass = a.ID
	}
	return e
}

type xmlText struct {
	Type  string `xml:"type,attr,omitempty"`
	Value string `xml:",chardata"`
}

type metainfo struct {
	XMLName         xml.Name   `xml:"component"`
	Type            string     `xml:"type,attr"`
	ID              string     `xml:"id"`
	MetadataLicense string     `xml:"metadata_license"`
	ProjectLicense  string     `xml:"project_license,omitempty"`
	Name            string     `xml:"name"`
	Summary         string     `xml:"summary"`
	Developer       *developer `xml:"developer,omitempty"`
	Description     []string   `xml:"description>p"`
	Launchable      xmlText    `xml:"launchable"`
	URLs            []xmlText  `xml:"url"`
	Screenshots     *shots     `xml:"screenshots,omitempty"`
	Binary          string     `xml:"provides>binary,omitempty"`
	Releases        *releases  `xml:"releases,omitempty"`
	ContentRating   xmlText    `xml:"content_rating"`
}

type developer struct {
	ID   string `xml:"id,attr"`
	Name string `xml:"name"`
}

type shots struct {
	List []shot `xml:"screenshot"`
}

type shot struct {
	Type  string `xml:"type,attr,omitempty"`
	Image string `xml:"image"`
}

type releases struct {
	List []release `xml:"release"`
}

type release struct {
	Version string `xml:"version,attr"`
	Date    string `xml:"date,attr,omitempty"`
}

// Metainfo returns the app's AppStream metainfo file, installed as
// ID + ".metainfo.xml" in share/metainfo. Software centres and Flathub
// read it; exe is the program's command name.
func (a *App) Metainfo(exe string) []byte {
	m := metainfo{
		Type:            "desktop-application",
		ID:              a.ID,
		MetadataLicense: "CC0-1.0",
		ProjectLicense:  a.License,
		Name:            a.Name,
		Summary:         firstNonEmpty(a.Summary, a.Name),
		Launchable:      xmlText{Type: "desktop-id", Value: a.ID + ".desktop"},
		Binary:          exe,
		ContentRating:   xmlText{Type: "oars-1.1"},
	}
	if a.Developer != "" {
		dom := a.ID
		if i := strings.LastIndexByte(dom, '.'); i > 0 {
			dom = dom[:i]
		}
		m.Developer = &developer{ID: dom, Name: a.Developer}
	}
	for _, p := range strings.Split(a.Description, "\n\n") {
		if p = strings.Join(strings.Fields(p), " "); p != "" {
			m.Description = append(m.Description, p)
		}
	}
	if len(m.Description) == 0 {
		m.Description = []string{m.Summary + "."}
	}
	if a.Homepage != "" {
		m.URLs = append(m.URLs, xmlText{"homepage", a.Homepage})
	}
	if a.BugTracker != "" {
		m.URLs = append(m.URLs, xmlText{"bugtracker", a.BugTracker})
	}
	for i, s := range a.Screenshots {
		sh := shot{Image: s}
		if i == 0 {
			sh.Type = "default"
			m.Screenshots = &shots{}
		}
		m.Screenshots.List = append(m.Screenshots.List, sh)
	}
	if a.Version != "" && !a.ReleaseDate.IsZero() { // AppStream needs the date
		r := release{Version: a.Version, Date: a.ReleaseDate.Format(time.DateOnly)}
		m.Releases = &releases{List: []release{r}}
	}
	b, _ := xml.MarshalIndent(m, "", "  ")
	return append([]byte(xml.Header), append(b, '\n')...)
}

// pngIcons returns the PNG icons and their pixel sizes.
func (a *App) pngIcons() (paths []string, sizes []int, err error) {
	for _, p := range a.Icons {
		if !strings.EqualFold(filepath.Ext(p), ".png") {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, nil, err
		}
		cfg, _, err := image.DecodeConfig(f)
		f.Close()
		if err != nil || cfg.Width != cfg.Height {
			return nil, nil, fmt.Errorf("pack: icon %s must be a square PNG", p)
		}
		paths, sizes = append(paths, p), append(sizes, cfg.Width)
	}
	return paths, sizes, nil
}

// ownMIME returns the file types that need a shared-mime-info package.
func (a *App) ownMIME() []assoc.FileType {
	var out []assoc.FileType
	for _, t := range a.Types.Files {
		if t.MIME != "" && len(t.Patterns) > 0 && (strings.Contains(t.MIME, "/x-") || strings.Contains(t.MIME, "/vnd.")) {
			out = append(out, t)
		}
	}
	return out
}

// InstallTreeOptions configure App.InstallTree.
//
// Experimental: new in 1.4.
type InstallTreeOptions struct {
	// Executable is the Linux build; empty means App.Executable.
	Executable string
	// Command is what the desktop entry starts. Empty means the
	// program's file name, which is looked for in the PATH.
	Command string
}

// InstallTree writes the Freedesktop layout of the app under dir, as it
// is installed below a prefix such as /usr: the program and Programs in
// bin, the desktop entry, metainfo, icons and MIME types under share,
// and LinuxFiles, which replace any of these with the same path. It is
// what AppDir puts in usr and Flatpak in app. Files already in dir are
// overwritten in place, so dir is best a new folder, not one in use.
//
// Experimental: new in 1.4.
func (a *App) InstallTree(dir string, opt *InstallTreeOptions) error {
	if err := a.check(); err != nil {
		return err
	}
	o := InstallTreeOptions{}
	if opt != nil {
		o = *opt
	}
	if o.Executable == "" {
		o.Executable = a.Executable
	}
	if o.Command == "" {
		o.Command = filepath.Base(o.Executable)
	}
	_, err := a.installTreeAs(dir, o.Executable, o.Command)
	return err
}

// installTree writes the Freedesktop layout (bin, share/applications,
// share/metainfo, share/icons, share/mime) under prefix and returns the
// root icon (the largest PNG up to 256 pixels) if there is one.
func (a *App) installTree(prefix, exePath string) (rootIcon string, err error) {
	return a.installTreeAs(prefix, exePath, filepath.Base(exePath))
}

// installTreeAs is installTree with the desktop entry starting command.
func (a *App) installTreeAs(prefix, exePath, command string) (rootIcon string, err error) {
	exe := filepath.Base(exePath)
	put := func(rel string, b []byte, mode os.FileMode) error {
		p := filepath.Join(prefix, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return writeFile(p, b, mode)
	}
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o755); err != nil {
		return "", err
	}
	if err := copyFile(filepath.Join(prefix, "bin", exe), exePath, 0o755); err != nil {
		return "", err
	}
	for _, src := range a.Programs {
		if err := a.checkProgram(src, exe); err != nil {
			return "", err
		}
		if err := copyFile(filepath.Join(prefix, "bin", filepath.Base(src)), src, 0o755); err != nil {
			return "", err
		}
	}
	if a.SVGIcon != "" {
		svg, err := os.ReadFile(a.SVGIcon)
		if err != nil {
			return "", err
		}
		if err := put("share/icons/hicolor/scalable/apps/"+a.ID+".svg", svg, 0o644); err != nil {
			return "", err
		}
	}
	if err := put("share/applications/"+a.ID+".desktop", a.DesktopEntry(command).File().Bytes(), 0o644); err != nil {
		return "", err
	}
	if err := put("share/metainfo/"+a.ID+".metainfo.xml", a.Metainfo(exe), 0o644); err != nil {
		return "", err
	}
	if t := a.ownMIME(); len(t) > 0 {
		if err := put("share/mime/packages/"+a.ID+".xml", assoc.MIMEPackage(t), 0o644); err != nil {
			return "", err
		}
	}
	paths, sizes, err := a.pngIcons()
	if err != nil {
		return "", err
	}
	best := -1
	for i, p := range paths {
		dir := filepath.Join(prefix, "share/icons/hicolor", fmt.Sprintf("%dx%d", sizes[i], sizes[i]), "apps")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		if err := copyFile(filepath.Join(dir, a.ID+".png"), p, 0o644); err != nil {
			return "", err
		}
		// Prefer the largest icon up to 256 pixels, else the smallest.
		switch {
		case best < 0:
			best = i
		case sizes[i] <= 256 && (sizes[best] > 256 || sizes[i] > sizes[best]):
			best = i
		case sizes[i] > 256 && sizes[best] > 256 && sizes[i] < sizes[best]:
			best = i
		}
	}
	if best >= 0 {
		rootIcon = filepath.Join(prefix, "share/icons/hicolor", fmt.Sprintf("%dx%d", sizes[best], sizes[best]), "apps", a.ID+".png")
	} else if a.SVGIcon != "" {
		rootIcon = filepath.Join(prefix, "share/icons/hicolor/scalable/apps", a.ID+".svg")
	}
	// Last, so that they can replace what was written above.
	for _, dst := range slices.Sorted(maps.Keys(a.LinuxFiles)) {
		if !filepath.IsLocal(filepath.FromSlash(dst)) {
			return "", fmt.Errorf("pack: LinuxFiles path %q leaves the package", dst)
		}
		files, err := sourceFiles(a.LinuxFiles[dst])
		if err != nil {
			return "", err
		}
		for _, f := range files {
			to := path.Join(dst, f.rel)
			mode := os.FileMode(0o644)
			if strings.HasPrefix(to, "bin/") {
				mode = 0o755
			}
			b, err := os.ReadFile(f.path)
			if err != nil {
				return "", err
			}
			if err := put(filepath.FromSlash(to), b, mode); err != nil {
				return "", err
			}
		}
	}
	return rootIcon, fixDirs(prefix)
}

// AppDir writes an AppDir (the unpacked form of an AppImage) for the
// Linux executable exe as dir/Name.AppDir and returns its path: AppRun,
// the desktop entry, icon and .DirIcon at the top, and the program,
// metainfo, icons and MIME types under usr. AppRun is a /bin/sh script
// that starts usr/bin/NAME, so that the process has the program's name
// (os.Args[0] is that path inside the AppDir; $ARGV0 is what was typed to
// start an AppImage). The desktop entry has the app's Version as
// X-AppImage-Version, unless DesktopKeys sets that key.
func (a *App) AppDir(dir, exe string) (string, error) {
	if err := a.check(); err != nil {
		return "", err
	}
	if exe == "" {
		exe = a.Executable
	}
	root := filepath.Join(dir, a.Name+".AppDir")
	if err := os.RemoveAll(root); err != nil {
		return "", err
	}
	icon, err := a.withImageVersion().installTree(filepath.Join(root, "usr"), exe)
	if err != nil {
		return "", err
	}
	name := filepath.Base(exe)
	if err := writeFile(filepath.Join(root, "AppRun"), appRun(name), 0o755); err != nil {
		return "", err
	}
	if err := appDirSymlink("usr/share/applications/"+a.ID+".desktop", filepath.Join(root, a.ID+".desktop")); err != nil {
		return "", err
	}
	if icon != "" {
		rel, _ := filepath.Rel(root, icon)
		top := a.ID + filepath.Ext(icon)
		if err := appDirSymlink(rel, filepath.Join(root, top)); err != nil {
			return "", err
		}
		if err := appDirSymlink(top, filepath.Join(root, ".DirIcon")); err != nil {
			return "", err
		}
	}
	return root, os.Chmod(root, 0o755)
}

// withImageVersion returns a copy of a whose desktop entry also has
// X-AppImage-Version, which tools such as Gear Lever show as an
// AppImage's version. Without a Version, or with the key in DesktopKeys,
// that is a itself.
func (a *App) withImageVersion() *App {
	const key = "X-AppImage-Version"
	if _, ok := a.DesktopKeys[key]; ok || a.Version == "" {
		return a
	}
	c := *a
	c.DesktopKeys = map[string]string{key: a.Version}
	maps.Copy(c.DesktopKeys, a.DesktopKeys)
	return &c
}

// appRun is the AppRun script of the program usr/bin/name. The AppImage
// runtime starts AppRun by that name: a link to the program would make
// "AppRun" the name ps, pkill and system monitors see (#535).
func appRun(name string) []byte {
	quoted := "'" + strings.ReplaceAll(name, "'", `'\''`) + "'"
	return []byte("#!/bin/sh\nhere=$(dirname \"$(readlink -f \"$0\")\")\nexec \"$here\"/usr/bin/" + quoted + " \"$@\"\n")
}

// appDirSymlink is os.Symlink with a clearer error on Windows, where a
// normal user may not create symbolic links unless Developer Mode is on
// (ERROR_PRIVILEGE_NOT_HELD).
func appDirSymlink(target, link string) error {
	err := os.Symlink(target, link)
	if err != nil && runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(1314)) {
		return fmt.Errorf("pack: an AppDir needs symbolic links, which Windows lets a user create only with Developer Mode on or as administrator: %w", err)
	}
	return err
}

// AppImageOptions configure App.AppImage.
type AppImageOptions struct {
	// Runtime is the path of the AppImage type 2 runtime for the target
	// architecture (runtime-x86_64, runtime-aarch64 and so on, from
	// https://github.com/AppImage/type2-runtime/releases). It is the
	// small static program at the front of every AppImage that mounts or
	// extracts the image.
	Runtime string
	// Executable is the Linux build; empty means App.Executable.
	Executable string
	// UpdateInfo is written into the runtime's .upd_info section for
	// AppImageUpdate, such as
	// "gh-releases-zsync|owner|repo|latest|Notes-*x86_64.AppImage.zsync".
	UpdateInfo string
	// Compression of the image; zero means Zstd, at level 19.
	Compression squashfs.Compression
	// ModTime fixes every timestamp, for reproducible builds.
	ModTime time.Time
}

// AppImage builds a single-file AppImage at out: the runtime followed by
// a SquashFS image of the AppDir. The program must not need shared
// libraries the target systems lack (a CGO_ENABLED=0 Go build needs
// none); AppRun needs /bin/sh. Modes inside the image are fixed (0755 for
// the program, AppRun and
// directories, 0644 for the rest) wherever it is built; on Windows the
// AppImage file itself still needs chmod +x on Linux, as a download does.
func (a *App) AppImage(out string, opt *AppImageOptions) error {
	if opt == nil || opt.Runtime == "" {
		return errors.New("pack: AppImage needs AppImageOptions.Runtime")
	}
	rt, err := runtimeBytes(opt.Runtime, opt.UpdateInfo)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp(filepath.Dir(out), ".appdir-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	root, err := a.AppDir(work, opt.Executable)
	if err != nil {
		return err
	}
	return writeAppImage(out, rt, appDirFS{os.DirFS(root), root, packMode}, opt)
}

// writeAppImage writes the runtime rt and a SquashFS image of fsys to out.
func writeAppImage(out string, rt []byte, fsys fs.FS, opt *AppImageOptions) error {
	tmp := out + ".tmp"
	f, err := os.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, err = f.Write(rt)
	if err == nil {
		o := &squashfs.Options{Compression: opt.Compression, ModTime: opt.ModTime}
		if o.Compression == 0 || o.Compression == squashfs.Zstd {
			// Above squashfs's own 15: at the same level compress/zstd
			// gives a larger result than libzstd, which other AppImage
			// tools use (#537).
			o.Level = 19
		}
		err = squashfs.Write(f, fsys, o)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, out)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// runtimeBytes reads the runtime, checks that it is an AppImage type 2
// runtime whose ELF data ends where the image must start, and fills in
// the update information.
func runtimeBytes(path, update string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) < 11 || string(b[8:11]) != "AI\x02" {
		return nil, errors.New("pack: runtime is not an AppImage type 2 runtime")
	}
	f, err := elf.NewFile(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("pack: runtime: %w", err)
	}
	var shoff, shentsize, shnum int64
	o := f.ByteOrder
	if f.Class == elf.ELFCLASS64 {
		shoff, shentsize, shnum = int64(o.Uint64(b[0x28:])), int64(o.Uint16(b[0x3a:])), int64(o.Uint16(b[0x3c:]))
	} else {
		shoff, shentsize, shnum = int64(o.Uint32(b[0x20:])), int64(o.Uint16(b[0x2e:])), int64(o.Uint16(b[0x30:]))
	}
	// The runtime finds the image at the end of its section header table.
	if end := shoff + shentsize*shnum; end != int64(len(b)) {
		if end <= 0 || end > int64(len(b)) {
			return nil, errors.New("pack: runtime has an unexpected layout")
		}
		b = b[:end]
	}
	if update != "" {
		s := f.Section(".upd_info")
		if s == nil {
			return nil, errors.New("pack: runtime has no .upd_info section")
		}
		if s.Type == elf.SHT_NOBITS || s.Offset > uint64(len(b)) || s.Size > uint64(len(b))-s.Offset {
			return nil, errors.New("pack: runtime's .upd_info section is outside the file")
		}
		if uint64(len(update)) >= s.Size {
			return nil, fmt.Errorf("pack: update information longer than %d bytes", max(s.Size, 1)-1)
		}
		clear(b[s.Offset : s.Offset+s.Size])
		copy(b[s.Offset:], update)
	}
	return b, nil
}

// FlatpakOptions configure App.Flatpak.
type FlatpakOptions struct {
	// Executable is the Linux build; empty means App.Executable.
	Executable string
	// Runtime and RuntimeVersion name the Flatpak runtime; empty means
	// "org.freedesktop.Platform" "26.08" (with the matching Sdk). A later
	// version of this package may name a newer one; set RuntimeVersion to
	// stay on one, and always with another Runtime.
	Runtime, RuntimeVersion string
	// Permissions are the finish-args; nil means FlatpakPermissions.
	// Add "--share=network" for network access, "--socket=pulseaudio"
	// for sound, "--filesystem=..." for files outside the portals.
	Permissions []string
	// Base and BaseVersion name a base app whose files the Flatpak
	// starts from, such as "io.qt.qtwebengine.BaseApp" in "6.9" for a
	// program on Qt WebEngine, with the runtime that the base app is
	// built for. Base needs a BaseVersion. The permissions and
	// environment that the base app asks for go into Permissions, and
	// its clean-up commands need a manifest of your own.
	//
	// Experimental: new in 1.4.
	Base, BaseVersion string
}

// FlatpakPermissions are the default sandbox permissions: Wayland with
// an X11 fallback, GPU access, and the tray watcher (sys/tray).
// Notifications, file dialogs, global shortcuts and the like go through
// portals and need none. Do not modify it; copy it.
var FlatpakPermissions = []string{
	"--socket=wayland",
	"--socket=fallback-x11",
	"--share=ipc",
	"--device=dri",
	"--talk-name=org.kde.StatusNotifierWatcher",
}

// Flatpak writes a flatpak-builder manifest for the prebuilt executable
// into dir as ID + ".json", with the files it installs under dir/app,
// which is replaced (one that has files but was not written here is
// refused), and returns the manifest's path. Build and install it with
//
//	flatpak-builder --user --install --force-clean build dir/ID.json
//
// or export to a repository for Flathub or a bundle with
// flatpak build-bundle.
func (a *App) Flatpak(dir string, opt *FlatpakOptions) (string, error) {
	if err := a.check(); err != nil {
		return "", err
	}
	o := FlatpakOptions{}
	if opt != nil {
		o = *opt
	}
	if o.Executable == "" {
		o.Executable = a.Executable
	}
	if o.Runtime == "" {
		o.Runtime = flatpakrt.Platform
	}
	if o.RuntimeVersion == "" {
		o.RuntimeVersion = flatpakrt.Version
	}
	if o.Permissions == nil {
		o.Permissions = FlatpakPermissions
	}
	if (o.Base == "") != (o.BaseVersion == "") {
		return "", errors.New("pack: a Flatpak base app needs both Base and BaseVersion")
	}
	files := filepath.Join(dir, "app")
	if err := a.replaceTree(files, o.Executable); err != nil {
		return "", err
	}
	sdk := strings.TrimSuffix(o.Runtime, ".Platform") + ".Sdk"
	m := map[string]any{
		"app-id":          a.ID,
		"runtime":         o.Runtime,
		"runtime-version": o.RuntimeVersion,
		"sdk":             sdk,
		"command":         filepath.Base(o.Executable),
		"finish-args":     o.Permissions,
		"modules": []any{map[string]any{
			"name":           strings.ToLower(strings.ReplaceAll(a.Name, " ", "-")),
			"buildsystem":    "simple",
			"build-commands": []string{"cp -r --no-preserve=ownership . ${FLATPAK_DEST}/"},
			"sources":        []any{map[string]any{"type": "dir", "path": "app"}},
		}},
	}
	if o.Base != "" {
		m["base"], m["base-version"] = o.Base, o.BaseVersion
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, a.ID+".json")
	return p, writeFile(p, append(b, '\n'), 0o644)
}

// replaceTree writes the install tree to files, replacing one written
// before. It refuses a folder that has files but no metainfo file, which
// every tree has: Dir may be the project's own folder, with sources in
// app/. The tree is written beside it first, so a failure leaves the old
// one.
func (a *App) replaceTree(files, exe string) error {
	old, err := os.ReadDir(files)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(old) > 0 && !hasMetainfo(files) {
		return fmt.Errorf("pack: %s has files that no Flatpak build wrote; remove it or use another folder", files)
	}
	if err := os.MkdirAll(filepath.Dir(files), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(files), "app.*.tmp")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)                      // no-op after the rename
	if err := os.Chmod(tmp, 0o755); err != nil { // MkdirTemp makes it 0700
		return err
	}
	if _, err := a.installTree(tmp, exe); err != nil {
		return err
	}
	if err := os.RemoveAll(files); err != nil {
		return err
	}
	return os.Rename(tmp, files)
}

func hasMetainfo(prefix string) bool {
	entries, _ := os.ReadDir(filepath.Join(prefix, "share", "metainfo"))
	return slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return strings.HasSuffix(e.Name(), ".metainfo.xml") })
}

// appDirFS is an AppDir written by App.AppDir, as squashfs.Write reads it
// for the image. It reports the modes the package gives its files (0755
// for directories and the program in usr/bin, 0644 for the rest, 0777 for
// symbolic links) rather than the ones on disk, and symbolic link targets
// with forward slashes. On Windows the disk has neither: os.Stat reports
// 0666 for every file, so the program in an AppImage built there would
// not run, and os.Symlink stores "usr/bin/notes" as "usr\bin\notes", a
// target that does not exist on Linux (#185). Elsewhere the disk already
// holds these modes and targets, so the image is the same.
type appDirFS struct {
	fs.FS
	dir string
	// mode gives the mode in the image of the entry name, which has
	// mode m on disk.
	mode func(name string, m fs.FileMode) fs.FileMode
}

func (d appDirFS) Stat(name string) (fs.FileInfo, error) {
	fi, err := fs.Stat(d.FS, name)
	if err != nil {
		return nil, err
	}
	return packInfo{fi, d.mode(name, fi.Mode())}, nil
}

func (d appDirFS) Lstat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "lstat", Path: name, Err: fs.ErrInvalid}
	}
	fi, err := os.Lstat(filepath.Join(d.dir, filepath.FromSlash(name)))
	if err != nil {
		return nil, err
	}
	return packInfo{fi, d.mode(name, fi.Mode())}, nil
}

func (d appDirFS) ReadLink(name string) (string, error) {
	if !fs.ValidPath(name) {
		return "", &fs.PathError{Op: "readlink", Path: name, Err: fs.ErrInvalid}
	}
	t, err := os.Readlink(filepath.Join(d.dir, filepath.FromSlash(name)))
	return filepath.ToSlash(t), err
}

// packMode is the mode the AppDir entry name (slash-separated, relative to
// the AppDir) gets in the image, given its type in m.
func packMode(name string, m fs.FileMode) fs.FileMode {
	switch {
	case m&fs.ModeSymlink != 0:
		return fs.ModeSymlink | 0o777
	case m.IsDir():
		return fs.ModeDir | 0o755
	case m.IsRegular() && (name == "AppRun" || strings.HasPrefix(name, "usr/bin/")):
		return 0o755
	case m.IsRegular():
		return 0o644
	}
	return m
}

// packInfo is a FileInfo with its mode replaced.
type packInfo struct {
	fs.FileInfo
	mode fs.FileMode
}

func (i packInfo) Mode() fs.FileMode { return i.mode }
