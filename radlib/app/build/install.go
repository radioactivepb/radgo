package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/app/pack"
)

// DefaultInstallPrefix is where [Builder.Install] installs when
// InstallOptions.Prefix is empty.
//
// Experimental: new in 1.4.
const DefaultInstallPrefix = "/usr/local"

// InstallOptions configure [Builder.Install]. The zero value installs
// the build for this machine under DefaultInstallPrefix.
//
// Experimental: new in 1.4.
type InstallOptions struct {
	// Prefix is the folder the program is installed under, an absolute
	// path such as "/usr" (a shell does not expand "~" in -Dprefix=~/x;
	// use os.UserHomeDir). Empty means DefaultInstallPrefix.
	Prefix string
	// DestDir, when not empty, is put in front of Prefix for the writing
	// only, as with make install: a distribution packages the tree made
	// there. A relative one counts from the project root.
	DestDir string
	// Target is the build to install. Zero means this machine's.
	Target Target
	// Programs are further Exe steps whose programs go into bin beside
	// the main one. Each must be built for the same Target.
	Programs []*Step
	// Files are more files and folders, such as licenses or a libexec
	// folder, keyed by their slash path under Prefix
	// ("share/licenses/pad"), each the path of a file or folder relative
	// to the project root. A folder brings every file in it (not .git,
	// nor links to folders). One with the path of a file that the step
	// writes itself (share/applications/ID.desktop) replaces it, and
	// one here replaces one of App.LinuxFiles. They are read when the
	// step runs, so another step may make them (DependOn).
	Files map[string]string
	// Icons replace App.Icons; nil keeps them.
	Icons []string
}

// Install adds a step that installs exe as "make install" would: the
// program in Prefix/bin and, for app, its desktop entry, metainfo, icons
// and MIME types under Prefix/share, laid out as in the AppImage (see
// pack.App.InstallTree), then App.LinuxFiles and InstallOptions.Files.
// app may be nil for a program without these, and is copied and
// completed as for [Builder.AppImage]. On macOS only the programs and
// InstallOptions.Files are written (use [Builder.MacApp] for the app
// itself), and there is no install step for Windows (see
// [Builder.WindowsInstaller]).
//
// The desktop entry starts the program by its name when Prefix is /usr
// or /usr/local, and by its full path otherwise.
//
// Every file is written beside its place and renamed over it, so that a
// program that is running keeps its own. Files in bin, sbin and libexec
// get mode 0755, as do those executable on disk or starting with "#!";
// others get 0644, and new folders 0755, whatever the umask. The step
// never asks for administrator rights: it fails, before writing
// anything, if a folder cannot be written. Do not run build.go as root,
// which would compile as root; install below a DestDir and copy that as
// root instead. No record is kept, so there is no uninstall (app/install
// installs for one user and keeps one), and no icon cache or desktop
// database is updated.
//
// The step depends on exe and Programs and always runs. It fails when it
// is to run if a program is not built for Target. It panics if exe is
// not an Exe step, if a key of Files leaves Prefix, and like
// [Builder.Step].
//
// Experimental: new in 1.4.
func (b *Builder) Install(name string, exe *Step, app *pack.App, opt *InstallOptions) *Step {
	o := InstallOptions{}
	if opt != nil {
		o = *opt
	}
	mustExe(exe, "Install")
	if o.Target == (Target{}) {
		o.Target = Host()
	}
	if o.Prefix == "" {
		o.Prefix = DefaultInstallPrefix
	}
	o.Programs = programSteps(o.Programs)
	checkPrograms("Install", exe, o.Programs)
	o.Files = maps.Clone(o.Files)
	for k := range o.Files {
		if !filepath.IsLocal(filepath.FromSlash(k)) {
			panic(fmt.Sprintf("build: Install: Files path %q leaves the prefix", k))
		}
	}
	var a *pack.App
	if app != nil {
		c := b.appCopy(app, o.Icons)
		a = &c
	}
	steps := append([]*Step{exe}, o.Programs...)
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		return b.install(ctx, r, a, steps, &o)
	})
	for _, p := range steps {
		if p.Binary(o.Target) == "" {
			s.invalid = fmt.Errorf("%s is not built for %s", p.name, o.Target)
		}
	}
	prefix := filepath.ToSlash(o.Prefix)
	switch {
	case o.Target.OS == "windows":
		s.invalid = errors.New("there is no install step for Windows: see Builder.WindowsInstaller")
	case !strings.HasPrefix(prefix, "/") && !filepath.IsAbs(o.Prefix):
		s.invalid = fmt.Errorf("prefix %q is not an absolute path", o.Prefix)
	}
	return s.DependOn(steps...)
}

// install runs an Install step. steps are the Exe steps, the main one
// first.
func (b *Builder) install(ctx context.Context, r *Run, a *pack.App, steps []*Step, o *InstallOptions) error {
	// files maps each slash path under the prefix to its source.
	files := map[string]string{}
	prefix := path.Clean(filepath.ToSlash(o.Prefix))
	var programs []string
	for _, s := range steps {
		programs = append(programs, s.Binary(o.Target))
	}
	darwin := o.Target.OS == "darwin"
	if a != nil && !darwin {
		staging, err := os.MkdirTemp("", "install-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(staging)
		c := *a
		c.Programs = append(slices.Clone(c.Programs), programs[1:]...)
		c.LinuxFiles = nil // copied below, with the modes of this step
		c.Executable = programs[0]
		command := filepath.Base(programs[0])
		if prefix != "/usr" && prefix != "/usr/local" {
			command = path.Join(prefix, "bin", command)
		}
		if err := c.InstallTree(staging, &pack.InstallTreeOptions{Executable: programs[0], Command: command}); err != nil {
			return err
		}
		err = filepath.WalkDir(staging, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(staging, p)
			files[filepath.ToSlash(rel)] = p
			return err
		})
		if err != nil {
			return err
		}
	} else {
		if a != nil {
			programs = append(programs, a.Programs...)
		}
		for _, p := range programs {
			to := "bin/" + filepath.Base(p)
			if other, ok := files[to]; ok && other != p {
				return fmt.Errorf("%s and %s would both be %s", other, p, to)
			}
			files[to] = p
		}
	}
	// Later maps replace earlier ones; two entries of one map may not
	// write one file.
	var own []map[string]string
	if a != nil && !darwin {
		own = append(own, a.LinuxFiles)
	}
	for _, m := range append(own, o.Files) {
		seen := map[string]string{}
		for _, key := range slices.Sorted(maps.Keys(m)) {
			if !filepath.IsLocal(filepath.FromSlash(key)) {
				return fmt.Errorf("file path %q leaves the prefix", key)
			}
			src := b.abs(m[key], ".")
			fi, err := os.Stat(src)
			if err != nil {
				return err
			}
			found := []string{src}
			if fi.IsDir() {
				if found, err = b.expandPaths([]string{src}); err != nil {
					return err
				}
			}
			for _, p := range found {
				rel := "."
				if fi.IsDir() {
					if rel, err = filepath.Rel(src, p); err != nil {
						return err
					}
				}
				to := path.Join(key, filepath.ToSlash(rel))
				if other, ok := seen[to]; ok && other != p {
					return fmt.Errorf("%s and %s would both be %s", other, p, to)
				}
				seen[to], files[to] = p, p
			}
		}
	}

	root := filepath.FromSlash(prefix)
	if o.DestDir != "" {
		root = filepath.Join(b.abs(o.DestDir, "."), root[len(filepath.VolumeName(root)):])
	}
	names := slices.Sorted(maps.Keys(files))
	// Look at every folder before writing into the first, so that a
	// missing right leaves nothing half installed.
	checked := map[string]bool{}
	for _, name := range names {
		to := filepath.Join(root, filepath.FromSlash(name))
		if fi, err := os.Stat(to); err == nil && fi.IsDir() {
			return fmt.Errorf("%s is a folder, not a file", to)
		}
		dir := filepath.Dir(to)
		if checked[dir] {
			continue
		}
		checked[dir] = true
		if err := canWrite(dir); err != nil {
			return installError(err)
		}
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		to := filepath.Join(root, filepath.FromSlash(name))
		top, _, _ := strings.Cut(name, "/")
		program := top == "bin" || top == "sbin" || top == "libexec"
		if err := installFile(to, files[name], program); err != nil {
			return installError(err)
		}
		r.Logf("installed %s", to)
	}
	r.Printf("installed %d files in %s", len(names), root)
	return nil
}

// installError adds what to do about a missing right.
func installError(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w; the install step does not ask for administrator rights: choose a Prefix of your own, or install below a DestDir and copy that as root", err)
	}
	return err
}

// canWrite reports why files cannot be made in dir, or in the folder
// that dir would be made in.
func canWrite(dir string) error {
	for {
		fi, err := os.Stat(dir)
		switch {
		case err == nil && !fi.IsDir():
			return fmt.Errorf("%s is not a folder", dir)
		case err == nil:
			f, err := os.CreateTemp(dir, ".install-*")
			if err != nil {
				return err
			}
			f.Close()
			return os.Remove(f.Name())
		case !errors.Is(err, fs.ErrNotExist) || filepath.Dir(dir) == dir:
			return err
		}
		dir = filepath.Dir(dir)
	}
}

// makeDirs makes dir and its missing parents with mode 0755, whatever
// the umask. It leaves the mode of folders that are there.
func makeDirs(dir string) error {
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		return nil
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := makeDirs(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil
		}
		return err
	}
	return os.Chmod(dir, 0o755)
}

// installFile writes the file src beside to and renames it over to, so
// that a program running from to keeps its file.
func installFile(to, src string, program bool) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", src)
	}
	mode, err := archiveMode(in, fi, program)
	if err != nil {
		return err
	}
	if err := makeDirs(filepath.Dir(to)); err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(to), ".install-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name()) // no-op after the rename
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(out.Name(), mode)
	}
	if err == nil {
		err = os.Rename(out.Name(), to)
	}
	return err
}
