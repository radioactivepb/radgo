package lspedit

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/buffer"
)

func TestHasVersionControlName(t *testing.T) {
	for _, c := range []struct {
		path          string
		unix, windows bool
	}{
		// Unix paths.
		{"/w/.git/config", true, true},
		{"/w/.GIT/config", true, true},
		{"/w/.Git", true, true},
		{"/w/sub/.git/hooks/pre-commit", true, true},
		{"/w/.hg/hgrc", true, true},
		{"/w/.SVN/wc.db", true, true},
		{"/.git", true, true},
		{"/w/a.go", false, false},
		{"/w/git/config", false, false},
		{"/w/.gitignore", false, false},
		{"/w/.github/ci.yml", false, false},
		{"/w/a.git/config", false, false},
		{"/w/.git-old/config", false, false},
		{"/w/.hgignore", false, false},
		// On Windows these name the folder too; elsewhere they are other names.
		{"/w/.git./config", false, true},
		{"/w/.git /config", false, true},
		{"/w/GIT~1/config", false, true},
		// Windows paths: elsewhere a backslash is part of a name.
		{`C:\w\.git\config`, false, true},
		{`C:\w\.GiT`, false, true},
		{`C:\w\.git.\config`, false, true},
		{`C:\w\.git \config`, false, true},
		{`C:\w\.git . .\config`, false, true},
		{`C:\w\GIT~1\config`, false, true},
		{`C:\w\git~1\config`, false, true},
		{`C:\w\HG~1\hgrc`, false, true},
		{`C:\w\SVN~1\wc.db`, false, true},
		{`C:\w\.git::$INDEX_ALLOCATION\config`, false, true},
		{`C:\w\.hg:$I30:$INDEX_ALLOCATION`, false, true},
		{`\\host\share\.svn\wc.db`, false, true},
		{`C:\w\a.go`, false, false},
		{`C:\w\git\config`, false, false},
		{`C:\w\.gitignore`, false, false},
		{`C:\w\GIT~2\config`, false, false},
		{`C:\w\GITIGN~1`, false, false},
		{`C:\w\.git_\config`, false, false},
		{`C:\w\ .git\config`, false, false},
	} {
		if got := hasVersionControlName(c.path, false); got != c.unix {
			t.Errorf("hasVersionControlName(%q, false) = %v", c.path, got)
		}
		if got := hasVersionControlName(c.path, true); got != c.windows {
			t.Errorf("hasVersionControlName(%q, true) = %v", c.path, got)
		}
	}
}

// A server's edit does not change the files of a version control system in
// the workspace: they hold commands that its tools run.
func TestEditRefusesVersionControlFiles(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".git/config", ".GIT/config", "sub/.git/hooks/pre-commit", ".hg/hgrc", ".svn/wc.db", ".jj/repo/config", ".git"} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.RemoveAll(filepath.Join(root, ".git")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("old\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		we := &lsp.WorkspaceEdit{Changes: map[lsp.URI][]lsp.TextEdit{lsp.FileURI(p): {{NewText: "new "}}}}
		if err := applyEdit(we, nil, nil, 0, nil, nil, []string{root}); err == nil {
			t.Errorf("%s: applied", name)
		}
		if b, err := os.ReadFile(p); err != nil || string(b) != "old\n" {
			t.Errorf("%s is now %q, %v", name, b, err)
		}
	}
	// Names that only look alike are ordinary files.
	for _, name := range []string{".gitignore", ".github/ci.yml", "git/config"} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("old\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		we := &lsp.WorkspaceEdit{Changes: map[lsp.URI][]lsp.TextEdit{lsp.FileURI(p): {{NewText: "new "}}}}
		if err := applyEdit(we, nil, nil, 0, nil, nil, []string{root}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The path is judged as the server writes it and where its links lead.
func TestEditRefusesVersionControlPaths(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{".git/refs", "data", "x", "sub/.hg"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := []string{".git/config", ".git/refs/main", "data/config", "a.txt", "sub/.hg/hgrc"}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(f)), []byte("old\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	unchanged := func(what string) {
		t.Helper()
		for _, f := range files {
			if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f))); err != nil || string(b) != "old\n" {
				t.Fatalf("%s: %s is now %q, %v", what, f, b, err)
			}
		}
	}
	refused := func(us ...lsp.URI) {
		t.Helper()
		we := &lsp.WorkspaceEdit{Changes: map[lsp.URI][]lsp.TextEdit{}}
		for _, u := range us {
			we.Changes[u] = []lsp.TextEdit{{NewText: "new "}}
		}
		if err := applyEdit(we, nil, nil, 0, nil, nil, []string{root}); !errors.Is(err, errVersionControl) {
			t.Errorf("%s: %v", us, err)
		}
		unchanged(string(us[0]))
	}
	base := lsp.FileURI(root)
	refused(base + "/x/../.git/config")
	refused(base + "/x/%2E%2E/.git/config")
	refused(base + "/%2Egit/config")
	// The whole edit is refused for one such file.
	refused(lsp.FileURI(filepath.Join(root, "a.txt")), lsp.FileURI(filepath.Join(root, ".git", "config")))

	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(filepath.Join(root, filepath.FromSlash(target)), filepath.Join(root, filepath.FromSlash(name))); err != nil {
			t.Skip(err)
		}
	}
	// Links into the folder, to it and to one of its files.
	link(".git/refs", "refs")
	refused(base + "/refs/main")
	refused(base + "/refs/../config") // .git/config, not a file of root
	link(".git", "meta")
	refused(base + "/meta/config")
	link(".git/config", "settings")
	refused(base + "/settings")
	// A folder that is a link named .hg is refused by its name.
	if err := os.Remove(filepath.Join(root, "sub", ".hg", "hgrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "sub", ".hg")); err != nil {
		t.Fatal(err)
	}
	link("data", "sub/.hg")
	files = []string{".git/config", ".git/refs/main", "data/config", "a.txt"}
	refused(base + "/sub/.hg/config")
}

// A file of a version control folder that is open with the server is not
// changed either.
func TestEditRefusesOpenVersionControlFile(t *testing.T) {
	_, _, b, _ := setup(t, "package a\n")
	u := lsp.FileURI(filepath.Join(t.TempDir(), ".git", "config"))
	buf := buffer.New([]byte("old\n"))
	d, err := b.c.Open(u, "plaintext", buf, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	we := &lsp.WorkspaceEdit{Changes: map[lsp.URI][]lsp.TextEdit{u: {{NewText: "new "}}}}
	if err := applyEdit(we, b.c, nil, 0, nil, nil, nil); !errors.Is(err, errVersionControl) {
		t.Errorf("applied: %v", err)
	}
	if s := string(buf.Bytes()); s != "old\n" {
		t.Errorf("the document is now %q", s)
	}
}

// A git repository need not be called .git: a bare one, or the folder a
// .git file points at.
func TestInGitDirectory(t *testing.T) {
	root := t.TempDir()
	bare := filepath.Join(root, "proj", ".bare")
	for _, dir := range []string{filepath.Join(bare, "objects"), filepath.Join(bare, "refs"), filepath.Join(bare, "hooks"), filepath.Join(root, "proj", "src", "refs")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	hook := filepath.Join(bare, "hooks", "pre-commit")
	src := filepath.Join(root, "proj", "src", "HEAD")
	for _, name := range []string{filepath.Join(bare, "HEAD"), hook, src} {
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]bool{
		hook: true, filepath.Join(bare, "config"): true, bare: true,
		src: false, filepath.Join(root, "proj"): false,
	} {
		if got := inGitDirectory(path); got != want {
			t.Errorf("inGitDirectory(%s) = %v", path, got)
		}
	}
	if !underVersionControl(lsp.FileURI(hook)) || underVersionControl(lsp.FileURI(src)) {
		t.Error("underVersionControl does not follow")
	}

	// A worktree inside its bare repository is not part of it.
	tree := filepath.Join(bare, "main")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".git", "m.go"} {
		if err := os.WriteFile(filepath.Join(tree, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if inGitDirectory(filepath.Join(tree, "m.go")) {
		t.Error("a worktree's file counts as the repository's")
	}

	// HEAD may be a link to a ref that is not there.
	if runtime.GOOS == "windows" {
		return
	}
	if err := os.Remove(filepath.Join(bare, "HEAD")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("refs/heads/main", filepath.Join(bare, "HEAD")); err != nil {
		t.Fatal(err)
	}
	if !inGitDirectory(hook) {
		t.Error("a repository whose HEAD is a link is not seen")
	}
}
