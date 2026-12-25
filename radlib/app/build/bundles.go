package build

import (
	"archive/zip"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// macInfo and flatpakInfo are what a MacApp and a Flatpak step wrote,
// for the steps that package it.
type macInfo struct{ bundle, name, version, arch string }

type flatpakInfo struct{ manifest, id, name, version, arch string }

// MacZipOptions configure [Builder.MacZip]. The zero value names the zip
// with the bundle's version and stamps it with [Builder.SourceDate].
type MacZipOptions struct {
	// Version goes into the zip's name. Empty means the bundle's.
	Version string
	// ModTime fixes every file time in the zip. Zero means
	// [Builder.SourceDate].
	ModTime time.Time
}

// MacZip adds a step that zips the bundle of a [Builder.MacApp] step as
// OutDir/Name-VERSION-macos-ARCH.zip (ARCH is universal, amd64 or
// arm64), which is how a .app is downloaded. The program keeps its
// executable bit, also when the zip is made on Windows. The step depends
// on macApp and is cacheable. It panics if macApp is not a MacApp step,
// and like [Builder.Step].
func (b *Builder) MacZip(name string, macApp *Step, opt *MacZipOptions) *Step {
	o := MacZipOptions{}
	if opt != nil {
		o = *opt
	}
	if macApp == nil || macApp.mac == nil {
		panic("build: MacZip needs a step made by MacApp")
	}
	m := *macApp.mac
	if o.Version == "" {
		o.Version = m.version
	}
	out := filepath.Join(b.outDir, versioned(m.name, o.Version)+"-macos-"+m.arch+".zip")
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		mtime := o.ModTime
		if mtime.IsZero() {
			mtime = b.SourceDate()
		}
		return zipBundle(out, m.bundle, mtime)
	})
	s.DependOn(macApp).Key(appKey(o))
	s.invalid = cmp.Or(checkVersion(o.Version), checkFileName(m.name))
	s.claim(out, "give one of them another Version")
	s.Outputs(out)
	return s
}

// zipBundle writes the directory bundle, with its own name as the top
// folder, into a zip at out. Modes come from the place in the bundle and
// not from the disk, as in the other packages (see archiveMode).
func zipBundle(out, bundle string, mtime time.Time) error {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(out), filepath.Base(out)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no-op after the rename
	defer f.Close()
	zw := zip.NewWriter(f)
	top := filepath.Base(bundle)
	fsys := os.DirFS(bundle)
	err = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		h := &zip.FileHeader{Name: path.Join(top, p), Modified: mtime}
		if d.IsDir() {
			h.Name += "/"
			h.SetMode(fs.ModeDir | 0o755)
			_, err := zw.CreateHeader(h)
			return err
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("zip: %s is not a regular file", p)
		}
		h.Method = zip.Deflate
		if strings.HasPrefix(p, "Contents/MacOS/") {
			h.SetMode(0o755)
		} else {
			h.SetMode(0o644)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		in, err := fsys.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(w, in)
		return err
	})
	if err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(f.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(f.Name(), out)
}

// DefaultFlatpakRuntimeRepo is the repository a .flatpak file names for
// getting its runtime: Flathub's. A later version of this package may
// name another.
func DefaultFlatpakRuntimeRepo() string { return "https://dl.flathub.org/repo/flathub.flatpakrepo" }

// flatpakArch is Flatpak's name for a GOARCH.
func flatpakArch(goarch string) string {
	if a, ok := appImageArch[goarch]; ok {
		return a
	}
	return goarch
}

// FlatpakBundleOptions configure [Builder.FlatpakBundle]. The zero value
// makes a "stable" bundle whose runtime comes from Flathub.
type FlatpakBundleOptions struct {
	// Branch is the application's branch. Empty means "stable".
	Branch string
	// RuntimeRepo is the .flatpakrepo URL that installing the file
	// offers to get the runtime from. Empty means
	// DefaultFlatpakRuntimeRepo.
	RuntimeRepo string
	// Args are extra flatpak-builder arguments, such as
	// "--install-deps-from=flathub" and "--user" to fetch the runtime
	// and SDK, or "--disable-rofiles-fuse" in a container.
	Args []string
	// NoSandbox makes the bundle without flatpak-builder, with
	// "flatpak build-init", "build-finish" and "build-export
	// --disable-sandbox", for containers in which bubblewrap cannot run
	// (no user namespaces). The runtime and SDK must be installed, and
	// Args are not used. The software catalogue that flatpak-builder
	// writes, which "flatpak info" and software centres take the version
	// and release notes from, is made with appstreamcli where it and its
	// compose plugin are installed (the package appstream-compose);
	// without them the step says so and the bundle has none.
	NoSandbox bool
}

// FlatpakBundle adds a step that runs flatpak-builder on the manifest of
// a [Builder.Flatpak] step and writes the result as one file,
// OutDir/Name-VERSION-ARCH.flatpak, which "flatpak install" takes. It
// needs flatpak and flatpak-builder, and the manifest's runtime and SDK
// installed (or Args that install them), so it runs on Linux. The step
// depends on manifest and is cacheable. It panics if manifest is not a
// Flatpak step, and like [Builder.Step].
func (b *Builder) FlatpakBundle(name string, manifest *Step, opt *FlatpakBundleOptions) *Step {
	o := FlatpakBundleOptions{}
	if opt != nil {
		o = *opt
		o.Args = append([]string(nil), o.Args...)
	}
	if manifest == nil || manifest.flatpak == nil {
		panic("build: FlatpakBundle needs a step made by Flatpak")
	}
	if o.Branch == "" {
		o.Branch = "stable"
	}
	if o.RuntimeRepo == "" {
		o.RuntimeRepo = DefaultFlatpakRuntimeRepo()
	}
	m := *manifest.flatpak
	out := filepath.Join(b.outDir, versioned(m.name, m.version)+"-"+m.arch+".flatpak")
	work := filepath.Join(b.cacheDir, "flatpak", name)
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		// flatpak-builder wants its state and build folders on one file
		// system, so both are in the cache.
		repo := filepath.Join(work, "repo")
		if err := os.RemoveAll(repo); err != nil {
			return err
		}
		if err := os.MkdirAll(work, 0o755); err != nil {
			return err
		}
		build := filepath.Join(work, "build")
		if o.NoSandbox {
			if err := flatpakByHand(ctx, r, m, o.Branch, build, repo); err != nil {
				return err
			}
		} else {
			args := []string{"--force-clean", "--arch=" + m.arch, "--default-branch=" + o.Branch,
				"--state-dir=" + filepath.Join(work, "state"), "--repo=" + repo}
			args = append(args, o.Args...)
			args = append(args, build, m.manifest)
			if err := r.Exec(ctx, "flatpak-builder", args...); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(b.outDir, 0o755); err != nil {
			return err
		}
		return r.Exec(ctx, "flatpak", "build-bundle", "--arch="+m.arch,
			"--runtime-repo="+o.RuntimeRepo, repo, out, m.id, o.Branch)
	})
	_, noCompose := exec.LookPath("appstreamcli")
	s.DependOn(manifest).Key(appKey(o), strconv.FormatBool(noCompose == nil))
	s.invalid = cmp.Or(checkVersion(m.version), checkFileName(m.name))
	s.claim(out, "make one bundle of the app")
	s.Outputs(out)
	return s
}

// flatpakByHand does what flatpak-builder does for a manifest of
// pack.App.Flatpak, whose one module copies a folder of files, using
// only commands that run without a sandbox.
func flatpakByHand(ctx context.Context, r *Run, m flatpakInfo, branch, build, repo string) error {
	data, err := os.ReadFile(m.manifest)
	if err != nil {
		return err
	}
	var man struct {
		Runtime    string   `json:"runtime"`
		Version    string   `json:"runtime-version"`
		SDK        string   `json:"sdk"`
		Command    string   `json:"command"`
		FinishArgs []string `json:"finish-args"`
	}
	if err := json.Unmarshal(data, &man); err != nil {
		return fmt.Errorf("%s: %w", m.manifest, err)
	}
	if err := os.RemoveAll(build); err != nil {
		return err
	}
	if err := r.Exec(ctx, "flatpak", "build-init", "--arch="+m.arch, build, m.id, man.SDK, man.Runtime, man.Version); err != nil {
		return err
	}
	if err := os.CopyFS(filepath.Join(build, "files"), os.DirFS(filepath.Join(filepath.Dir(m.manifest), "app"))); err != nil {
		return err
	}
	if err := flatpakCatalog(ctx, r, filepath.Join(build, "files"), m.id); err != nil {
		return err
	}
	args := append([]string{"build-finish", "--command=" + man.Command}, man.FinishArgs...)
	if err := r.Exec(ctx, "flatpak", append(args, build)...); err != nil {
		return err
	}
	return r.Exec(ctx, "flatpak", "build-export", "--arch="+m.arch, "--disable-sandbox", repo, build, branch)
}

// flatpakCatalog writes the software catalogue, share/app-info, into
// files, as flatpak-builder does from the metainfo file. A bundle without
// it still installs and runs, so a machine that cannot make it only gets
// a line saying so. One that the project brought itself stays.
func flatpakCatalog(ctx context.Context, r *Run, files, id string) error {
	if _, err := os.Stat(filepath.Join(files, "share", "metainfo", id+".metainfo.xml")); err != nil {
		return nil
	}
	info := filepath.Join(files, "share", "app-info")
	if _, err := os.Stat(info); err == nil {
		return nil
	}
	err := r.Exec(ctx, "appstreamcli", "compose", "--no-net", "--prefix=/", "--origin="+id,
		"--result-root="+files, "--data-dir="+filepath.Join(info, "xmls"),
		"--icons-dir="+filepath.Join(info, "icons", "flatpak"), "--components="+id, files)
	if err == nil || ctx.Err() != nil {
		return ctx.Err()
	}
	r.Printf("flatpak: the bundle has no software catalogue: it needs appstreamcli with its compose plugin, and an icon of 64 pixels or more (%v)", err)
	return os.RemoveAll(info)
}
