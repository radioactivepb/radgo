// Command lspedit is a small code editor with a language server: it
// opens one Go, C or C++ file, starts gopls or clangd for it, and shows
// diagnostics, colours by meaning, completion, hover text, signature help,
// go to definition, rename, formatting and quick fixes (widget/lspedit).
// The status line shows the server's state.
//
//	go run ./examples/lspedit path/to/file.go
//
// With no file it edits a small Go program in a temporary folder, which
// it removes on exit. Primary+S saves.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/sys/shellenv"
	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/lspedit"
	"git.radon.win/radon/radgo/radui/widget/syntax"
	"git.radon.win/radon/radgo/radui/window"
)

const sample = `package main

import "fmt"

func greet(name string, times int) {
	for i := 0; i < times; i++ {
		fmt.Println("Hello,", name)
	}
}

func main() {
	greet("Ada", 2)
	var unused int
}
`

// server returns the language server command and language ID for a file.
func server(path string) (cmd, lang string, ok bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "gopls", "go", true
	case ".c", ".h":
		return "clangd", "c", true
	case ".cc", ".cpp", ".cxx", ".hpp", ".hh":
		return "clangd", "cpp", true
	}
	return "", "", false
}

// projectRoot returns the nearest folder at or above dir that holds a
// go.mod, compile_commands.json or .git, or else dir.
func projectRoot(dir string) string {
	for d := dir; ; {
		for _, m := range []string{"go.mod", "compile_commands.json", ".git"} {
			if _, err := os.Stat(filepath.Join(d, m)); err == nil {
				return d
			}
		}
		up := filepath.Dir(d)
		if up == d {
			return dir
		}
		d = up
	}
}

// editFolders is root, unless root is the home folder or a file system
// root: then server edits may change no file that is not open.
func editFolders(root string) []string {
	home, _ := os.UserHomeDir()
	if h, err := filepath.EvalSymlinks(home); err == nil {
		home = h // root is a real path too
	}
	if root == home || filepath.Dir(root) == root {
		return nil
	}
	return []string{root}
}

// findServer looks for a server on the shell's PATH, then where
// "go install" puts programs.
func findServer(ctx context.Context, name string) (string, error) {
	if p, err := shellenv.LookPath(ctx, name); err == nil {
		return p, nil
	}
	goExe, err := shellenv.LookPath(ctx, "go")
	if err != nil {
		goExe = "go"
	}
	if out, err := exec.CommandContext(ctx, goExe, "env", "GOPATH").Output(); err == nil {
		p := filepath.Join(strings.TrimSpace(string(out)), "bin", name)
		if filepath.Separator == '\\' {
			p += ".exe"
		}
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s is not installed", name)
}

// newEditor returns an editor on text, highlighted by path's language
// in light or dark colours as r's theme is, also when that changes. It
// sets r.OnThemeChange.
func newEditor(r *widget.Root, path, text string) *widget.CodeEditor {
	ed := widget.NewCodeEditor()
	ed.SetText(text)
	if g := grammars.ForFile(path, ""); g != nil {
		hl := syntax.New(g, themes.ForMode(r.Theme().Scheme == widget.Dark))
		ed.SetStyler(hl)
		// The semantic tokens' colours come from hl's theme too.
		r.OnThemeChange = func(t *widget.Theme) {
			hl.SetTheme(themes.ForMode(t.Scheme == widget.Dark))
			ed.Restyle()
		}
	}
	return ed
}

func main() {
	path := ""
	if len(os.Args) > 1 {
		path = os.Args[1]
	} else {
		dir, err := os.MkdirTemp("", "lspedit-")
		if err != nil {
			log.Fatal(err)
		}
		defer os.RemoveAll(dir)
		os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/hello\n\ngo 1.22\n"), 0o644)
		path = filepath.Join(dir, "main.go")
		if err := os.WriteFile(path, []byte(sample), 0o644); err != nil {
			log.Fatal(err)
		}
	}
	// Servers name files by their real path (on macOS /var is
	// /private/var), so open the document under that name too.
	path, err := filepath.Abs(path)
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err != nil {
		log.Fatal(err)
	}
	text, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	name, lang, ok := server(path)
	if !ok {
		log.Fatalf("%s: only Go, C and C++ files are supported", path)
	}

	var ws *lspedit.Workspace
	err = widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: filepath.Base(path) + " - lspedit", Width: 900, Height: 640},
	}, func(r *widget.Root) widget.Widget {
		ed := newEditor(r, path, string(text))
		ed.UseTabs = lang == "go"
		status := widget.NewStatusBar()
		say := func(s string) { status.SetText(name + ": " + s) }

		dir := projectRoot(filepath.Dir(path))
		start := func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error) {
			exe, err := findServer(ctx, name)
			if err != nil {
				return nil, err
			}
			cmd := exec.Command(exe)
			cmd.Dir = dir
			opt.RootURI = lsp.FileURI(dir)
			opt.ClientName = "radui lspedit example"
			return lsp.Start(ctx, cmd, opt)
		}
		ws = lspedit.NewWorkspace(r, start, &lspedit.WorkspaceOptions{
			OnStatus: func(s lspedit.Status, detail string) {
				if detail != "" {
					say(s.String() + ": " + strings.SplitN(detail, "\n", 2)[0])
				} else {
					say(s.String())
				}
			},
			// Server edits may change other files of the project only.
			EditFolders: editFolders(dir),
		})
		b, err := ws.Attach(ed, lsp.FileURI(path), lang, &lspedit.Options{
			OnOpenLocation: func(loc lsp.Location) {
				p, _ := loc.URI.Path()
				say(fmt.Sprintf("defined in %s, line %d", p, loc.Range.Start.Line+1))
			},
		})
		if err != nil {
			say(err.Error())
		} else {
			r.AddActions(b.Actions()...)
		}
		save := widget.NewAction("file.save", "Save", func() {
			if err := atomicfile.WriteFile(path, []byte(ed.Text()), nil); err != nil {
				say("save failed: " + err.Error())
				return
			}
			if b != nil && b.Document() != nil {
				b.Document().Saved(false)
			}
			say("saved")
		})
		save.SetShortcuts("Primary+S")
		r.AddActions(save)
		r.OnClose = func() bool {
			// Stop the server while the loop still runs.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			ws.Close(ctx)
			cancel()
			return true
		}
		ed.Focus()
		return widget.Column(widget.Grow(ed, 1), status)
	})
	if ws != nil {
		// When the app ended without asking the window (Quit, an
		// error), stop the server here. It does nothing after OnClose.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		ws.Close(ctx)
		cancel()
	}
	if err != nil {
		log.Fatal(err)
	}
}
