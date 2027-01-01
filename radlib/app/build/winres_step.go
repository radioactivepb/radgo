package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/pe"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// writeWinRes writes res for target t as a .syso file into the
// directory of the main package pkg (see ExeOptions.Windows). auto
// means App filled res in: another resource file in the package then
// skips them with a log line instead of failing.
func (b *Builder) writeWinRes(ctx context.Context, r *Run, t Target, moduleDir, pkg string, env []string, res *WinResources, base string, auto bool) error {
	cmd := b.goCommand(ctx, r, moduleDir, &t, env, "list", "-f", "{{.Dir}}{{range .SysoFiles}}\n{{.}}{{end}}", pkg)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := r.run(cmd); err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	dir, sysos := lines[0], lines[1:]
	name := winSysoName(t.Arch)
	for _, f := range sysos {
		if f == name || !hasRsrc(filepath.Join(dir, f)) {
			continue
		}
		if auto {
			// A file of ours from an earlier run would give the linker
			// two resource sections.
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			r.Logf("resources for %s left out: %s already has %s", t, dir, f)
			return nil
		}
		return fmt.Errorf("resources for %s: %s already has resources in %s, and the Go linker takes one resource file", t, dir, f)
	}
	rc := *res
	rc.Icons = make([]string, len(res.Icons))
	for i, f := range res.Icons {
		rc.Icons[i] = b.abs(f, ".")
	}
	if rc.OriginalFilename == "" {
		rc.OriginalFilename = t.ExeName(base)
	}
	data, err := rc.Syso(t.Arch)
	if auto && errors.Is(err, errNoIconImage) {
		r.Logf("icon for %s left out: %v", t, err)
		rc.Icons = nil
		data, err = rc.Syso(t.Arch)
	}
	if err != nil {
		return err
	}
	p := filepath.Join(dir, name)
	sum := sha256.Sum256(data)
	b.winresMu.Lock()
	defer b.winresMu.Unlock()
	if b.winresFiles == nil {
		b.winresFiles = map[string][32]byte{}
	}
	if old, ok := b.winresFiles[p]; ok {
		if old != sum {
			return fmt.Errorf("resources for %s: two steps embed different resources in %s", t, dir)
		}
		return nil
	}
	if old, err := os.ReadFile(p); err != nil || !bytes.Equal(old, data) {
		if err := writeAtomic(p, data, 0o644); err != nil {
			return err
		}
	}
	b.winresFiles[p] = sum
	return nil
}

// hasRsrc reports whether the object file p has a resource section.
// A file debug/pe cannot read is left to the linker.
func hasRsrc(p string) bool {
	f, err := pe.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	for _, s := range f.Sections {
		if s.Name == ".rsrc" || strings.HasPrefix(s.Name, ".rsrc$") {
			return true
		}
	}
	return false
}
