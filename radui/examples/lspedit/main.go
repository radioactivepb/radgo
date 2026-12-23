// Command lspedit is a small code editor with language servers: it opens
// one file, colours it by its language, starts the server for it if one
// is installed, and shows diagnostics, colours by meaning, completion,
// hover text, signature help, go to definition, rename, formatting and
// quick fixes (widget/lspedit). The status line shows the server's state.
//
//	go run ./examples/lspedit path/to/file.go
//
// The servers are the table below; only gopls and clangd have been
// tested. With no file it edits a small Go program in a temporary folder,
// which it removes on exit. Primary+S saves.
package main

import (
	"context"
	"errors"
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

// servers is the program's choice of language servers. Add a language by
// adding a line.
var servers = []lsp.ServerConfig{
	{Command: "gopls", Dirs: goBin,
		Languages:   map[string]string{".go": "go"},
		RootMarkers: []string{"go.work", "go.mod", ".git"}},
	{Command: "clangd",
		Languages:   map[string]string{".c": "c", ".h": "c", ".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".hpp": "cpp", ".hh": "cpp"},
		RootMarkers: []string{"compile_commands.json", ".git"}},
	{Command: "rust-analyzer",
		Languages:   map[string]string{".rs": "rust"},
		RootMarkers: []string{"Cargo.toml", ".git"}},
	{Command: "pyright-langserver", Args: []string{"--stdio"},
		Languages:   map[string]string{".py": "python", ".pyi": "python"},
		RootMarkers: []string{"pyproject.toml", "setup.py", "requirements.txt", ".git"}},
	{Command: "typescript-language-server", Args: []string{"--stdio"},
		Languages:   map[string]string{".ts": "typescript", ".tsx": "typescriptreact", ".js": "javascript", ".jsx": "javascriptreact", ".mjs": "javascript", ".cjs": "javascript"},
		RootMarkers: []string{"tsconfig.json", "package.json", ".git"}},
	{Command: "bash-language-server", Args: []string{"start"},
		Languages:   map[string]string{".sh": "shellscript", ".bash": "shellscript"},
		RootMarkers: []string{".git"}},
}

// goBin is where "go install" puts programs, for a gopls that is not on
// the PATH.
func goBin(ctx context.Context) []string {
	goExe, err := shellenv.LookPath(ctx, "go")
	if err != nil {
		return nil
	}
	out, err := exec.CommandContext(ctx, goExe, "env", "GOPATH").Output()
	if err != nil {
		return nil
	}
	var dirs []string
	for _, p := range filepath.SplitList(strings.TrimSpace(string(out))) {
		dirs = append(dirs, filepath.Join(p, "bin"))
	}
	return dirs
}

func main() {
	greet("Ada", 2)
	var unused int
}
`

// servers is the program's choice of language servers. Add a language by
// adding a line.
var servers = []lsp.ServerConfig{
	{Command: "gopls", Dirs: goBin,
		Languages:   map[string]string{".go": "go"},
		RootMarkers: []string{"go.work", "go.mod", ".git"}},
	{Command: "clangd",
		Languages:   map[string]string{".c": "c", ".h": "c", ".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".hpp": "cpp", ".hh": "cpp"},
		RootMarkers: []string{"compile_commands.json", ".git"}},
	{Command: "rust-analyzer",
		Languages:   map[string]string{".rs": "rust"},
		RootMarkers: []string{"Cargo.toml", ".git"}},
	{Command: "pyright-langserver", Args: []string{"--stdio"},
		Languages:   map[string]string{".py": "python", ".pyi": "python"},
		RootMarkers: []string{"pyproject.toml", "setup.py", "requirements.txt", ".git"}},
	{Command: "typescript-language-server", Args: []string{"--stdio"},
		Languages:   map[string]string{".ts": "typescript", ".tsx": "typescriptreact", ".js": "javascript", ".jsx": "javascriptreact", ".mjs": "javascript", ".cjs": "javascript"},
		RootMarkers: []string{"tsconfig.json", "package.json", ".git"}},
	{Command: "bash-language-server", Args: []string{"start"},
		Languages:   map[string]string{".sh": "shellscript", ".bash": "shellscript"},
		RootMarkers: []string{".git"}},
}

// goBin is where "go install" puts programs, for a gopls that is not on
// the PATH.
func goBin(ctx context.Context) []string {
	goExe, err := shellenv.LookPath(ctx, "go")
	if err != nil {
		return nil
	}
	out, err := exec.CommandContext(ctx, goExe, "env", "GOPATH").Output()
	if err != nil {
		return nil
	}
	var dirs []string
	for _, p := range filepath.SplitList(strings.TrimSpace(string(out))) {
		dirs = append(dirs, filepath.Join(p, "bin"))
	}
	return dirs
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
	text, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}

	var ls *lspedit.Servers
	err = widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: filepath.Base(path) + " - lspedit", Width: 900, Height: 640},
	}, func(r *widget.Root) widget.Widget {
		ed := widget.NewCodeEditor()
		ed.SetText(string(text))
		if g := grammars.ForFile(path, ""); g != nil {
			ed.SetStyler(syntax.New(g, themes.LightPlus()))
		}
		ed.UseTabs = filepath.Ext(path) == ".go"
		status := widget.NewStatusBar()

		ls = lspedit.NewServers(r, servers, &lspedit.ServersOptions{
			OnStatus: func(command, _ string, s lspedit.Status, detail string) {
				msg := command + ": " + s.String()
				if detail != "" && s != lspedit.StatusNotInstalled {
					msg += ": " + strings.SplitN(detail, "\n", 2)[0]
				}
				status.SetText(msg)
			},
			Configure: func(_, _ string, o *lsp.Options) {
				o.ClientName = "radui lspedit example"
			},
		})
		b, err := ls.Open(ed, path, &lspedit.Options{
			OnOpenLocation: func(loc lsp.Location) {
				p, _ := loc.URI.Path()
				status.SetText(fmt.Sprintf("defined in %s, line %d", p, loc.Range.Start.Line+1))
			},
		})
		switch {
		case errors.Is(err, lspedit.ErrNoServer):
			status.SetText("no language server for this file")
		case err != nil:
			status.SetText(err.Error())
		default:
			r.AddActions(b.Actions()...)
		}
		save := widget.NewAction("file.save", "Save", func() {
			if err := atomicfile.WriteFile(path, []byte(ed.Text()), nil); err != nil {
				status.SetText("save failed: " + err.Error())
				return
			}
			if b != nil && b.Document() != nil {
				b.Document().Saved(false)
			}
			status.SetText("saved")
		})
		save.SetShortcuts("Primary+S")
		r.AddActions(save)
		r.OnClose = func() bool {
			// Stop the servers while the loop still runs.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			ls.Close(ctx)
			cancel()
			return true
		}
		ed.Focus()
		return widget.Column(widget.Grow(ed, 1), status)
	})
	if ls != nil {
		// When the app ended without asking the window (Quit, an
		// error), stop the servers here. It does nothing after OnClose.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		ls.Close(ctx)
		cancel()
	}
	if err != nil {
		log.Fatal(err)
	}
}
