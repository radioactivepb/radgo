package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// hostile are positional candidates that a script must treat as text.
var hostile = []string{"a b.txt", "$(touch canary)", "`touch canary`", "it's", "semi;colon", "col:on", "tab\tbad", "new\nline",
	"x’;touch canary;’b", ":8080", "bang!x", `du"q`, `back\slash`}

func compTree() *Command {
	global := flag.NewFlagSet("", flag.ContinueOnError)
	global.Var(NewChoice("auto", "auto", "always", "never"), "color", "when to use colour")
	global.Bool("v", false, "print more")
	open := flag.NewFlagSet("", flag.ContinueOnError)
	var out string
	open.StringVar(&out, "o", "", "write to `file`")
	open.StringVar(&out, "output", "", "write to `file`")
	open.Bool("a", false, "open all")
	open.Var(NewChoice("text", "text", "json"), "format", "output format\n(text or json)")
	return &Command{
		Global: global,
		Commands: []*Command{
			{Name: "open", Short: "Open files", Flags: open, Exec: func(context.Context, []string) error { return nil },
				Complete: func(_ context.Context, args []string, prefix string) ([]Completion, Directive) {
					var c []Completion
					for _, h := range hostile {
						if strings.HasPrefix(h, prefix) {
							c = append(c, Completion{Value: h})
						}
					}
					return c, NoFiles
				}},
			{Name: "remote", Short: "Manage remotes", Commands: []*Command{
				{Name: "add", Short: "Add a remote", Exec: func(context.Context, []string) error { return nil }},
			}},
			{Name: "edit", Short: "Edit files", Exec: func(context.Context, []string) error { return nil }},
			{Name: "cd", Short: "Change folder", Exec: func(context.Context, []string) error { return nil },
				Complete: func(context.Context, []string, string) ([]Completion, Directive) { return nil, DirsOnly }},
			{Name: "secret", Hidden: true, Exec: func(context.Context, []string) error { return nil }},
			CompletionCommand(),
		},
	}
}

func values(c []Completion) []string {
	var v []string
	for _, x := range c {
		v = append(v, x.Value)
	}
	return v
}

func TestComplete(t *testing.T) {
	tests := []struct {
		args   string // words split on '|'; the last is the current word
		syntax Syntax
		want   []string
		d      Directive
	}{
		{"", GNU, []string{"open", "remote", "edit", "cd", "completion"}, NoFiles},
		{"re", GNU, []string{"remote"}, NoFiles},
		{"remote|", GNU, []string{"add"}, NoFiles},
		{"-", GNU, []string{"--color", "-v"}, NoFiles},
		{"--c", GNU, []string{"--color"}, NoFiles},
		{"--color|", GNU, []string{"auto", "always", "never"}, NoFiles},
		{"--color|al", GNU, []string{"always"}, NoFiles},
		{"--color=n", GNU, []string{"--color=never"}, NoFiles},
		{"-v|open|--f", GNU, []string{"--format"}, NoFiles},
		{"open|-", GNU, []string{"-a", "--format", "-o", "--output", "--color", "-v"}, NoFiles},
		{"open|-o|", GNU, nil, 0},
		{"open|-ao|", GNU, nil, 0},
		{"open|-ao|x|--format|j", GNU, []string{"json"}, NoFiles},
		{"open|x|it", GNU, []string{"it's"}, NoFiles},
		{"open|--|-", GNU, nil, NoFiles},
		{"edit|", GNU, nil, 0},
		{"se", GNU, nil, NoFiles},
		{"completion|", GNU, []string{"bash", "zsh", "fish", "powershell"}, NoFiles},
		{"open|x|-", GoFlag, nil, NoFiles},
		{"-color|", GoFlag, []string{"auto", "always", "never"}, NoFiles},
		{"-c", GoFlag, []string{"-color"}, NoFiles},
	}
	for _, tt := range tests {
		args := strings.Split(tt.args, "|")
		c, d := Complete(context.Background(), compTree(), args, &Options{Name: "clitest", Syntax: tt.syntax})
		got := values(c)
		want := slices.Clone(tt.want)
		if tt.args == "open|--|-" || tt.args == "open|x|-" {
			got = slices.DeleteFunc(got, func(s string) bool { return !strings.HasPrefix(s, "-") })
		}
		slices.Sort(got)
		slices.Sort(want)
		if !reflect.DeepEqual(got, want) || d != tt.d {
			t.Errorf("Complete(%q, %v) = %q, %d; want %q, %d", args, tt.syntax, got, d, want, tt.d)
		}
	}
}

func TestCompleteProtocol(t *testing.T) {
	var b bytes.Buffer
	o := &Options{Name: "clitest", Stdout: &b}
	if err := Run(context.Background(), compTree(), []string{"__complete", "open", ""}, o); err != nil {
		t.Fatal(err)
	}
	want := "a b.txt\n$(touch canary)\n`touch canary`\nit's\nsemi;colon\ncol:on\nx’;touch canary;’b\n:8080\nbang!x\ndu\"q\nback\\slash\n:2\n"
	if b.String() != want {
		t.Errorf("protocol output %q, want %q", b.String(), want)
	}
	b.Reset()
	Run(context.Background(), compTree(), []string{"__completew", "wre"}, o)
	if b.String() != "remote\tManage remotes\n:2\n" {
		t.Errorf("__completew output %q", b.String())
	}
}

func TestScript(t *testing.T) {
	for _, sh := range []Shell{Bash, Zsh, Fish, PowerShell} {
		var b bytes.Buffer
		if err := Script(&b, sh, "my-app.v2"); err != nil {
			t.Fatal(err)
		}
		s := b.String()
		if !strings.Contains(s, "__complete") || !strings.Contains(s, "my-app.v2") {
			t.Errorf("%s: no callback", sh)
		}
		if !strings.Contains(s, "_my_app_v2_cli_complete") {
			t.Errorf("%s: function name not made safe", sh)
		}
		for _, l := range strings.Split(s, "\n") {
			if l = strings.TrimSpace(l); !strings.HasPrefix(l, "#") && (strings.Contains(l, "eval") || strings.Contains(l, "Invoke-Expression")) {
				t.Errorf("%s: script evaluates text: %q", sh, l)
			}
		}
	}
	for _, bad := range []string{"", "a b", "a;b", "$(x)", "a/b", "ü"} {
		if err := Script(io.Discard, Bash, bad); err == nil {
			t.Errorf("Script accepted name %q", bad)
		}
	}
	if err := Script(io.Discard, "tcsh", "x"); err == nil {
		t.Error("Script accepted tcsh")
	}
	var b bytes.Buffer
	if err := Run(context.Background(), compTree(), []string{"completion", "fish"}, &Options{Name: "clitest", Stdout: &b}); err != nil || !strings.Contains(b.String(), "complete -c clitest") {
		t.Errorf("completion command: %v %q", err, b.String())
	}
}

func TestChoice(t *testing.T) {
	c := NewChoice("a", "a", "b")
	if err := c.Set("c"); err == nil || c.String() != "a" {
		t.Errorf("Set(c): %v, value %q", err, c)
	}
	if err := c.Set("b"); err != nil || c.Get() != "b" {
		t.Errorf("Set(b): %v, value %q", err, c)
	}
	var b bytes.Buffer
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.Var(NewChoice("auto", "auto", "never"), "color", "when to use colour")
	Help(&b, &Command{Flags: fs, Exec: func(context.Context, []string) error { return nil }}, &Options{Name: "x"})
	if !strings.Contains(b.String(), `--color auto|never  when to use colour (default auto)`) {
		t.Errorf("help:\n%s", b.String())
	}
}

// TestMain lets the test binary act as the program the shell tests
// complete.
func TestMain(m *testing.M) {
	if os.Getenv("RADGO_CLI_TESTPROG") == "1" {
		Main(compTree(), &Options{Name: "clitest"})
	}
	os.Exit(m.Run())
}

// shellEnv puts a "clitest" program (this test binary) on PATH in a
// temporary folder, and returns the folder and the environment.
func shellEnv(t *testing.T, shell string) (string, []string) {
	t.Helper()
	if os.Getenv("RADGO_SHELL_TESTS") != "1" {
		t.Skip("set RADGO_SHELL_TESTS=1 to run the shell completion tests")
	}
	if runtime.GOOS == "windows" && shell != "pwsh" {
		t.Skip("only PowerShell completion is tested on Windows")
	}
	if _, err := exec.LookPath(shell); err != nil {
		t.Skipf("%s not installed", shell)
	}
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "clitest"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o755); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "RADGO_CLI_TESTPROG=1", "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "HOME="+dir)
	return dir, env
}

func runShell(t *testing.T, dir string, env []string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "canary")); err == nil {
		t.Fatalf("%s ran a candidate as a command", name)
	}
	return string(out)
}

func TestShellBash(t *testing.T) {
	dir, env := shellEnv(t, "bash")
	// eval, not source <(...): bash 3.2's source cannot read a pipe.
	script := `eval "$(clitest completion bash)" || exit 1
# show <line> <replaced> <words...>: what bash gives the function, as
# recorded from bash at a terminal: the text it will replace, and the
# line split into words.
show() { COMP_LINE=$1; COMP_POINT=${#1}; local word=$2; shift 2; COMP_WORDS=("$@"); COMP_CWORD=$(( $# - 1 )); COMPREPLY=(); _clitest_cli_complete clitest "$word"; printf '[%s]' "${COMPREPLY[@]}"; echo; }
show 'clitest re' re clitest re
show 'clitest open ' '' clitest open ''
show 'clitest --color=al' al clitest --color = al
show 'clitest --color=' '' clitest --color =
show 'clitest -v open --f' --f clitest -v open --f
show 'clitest open col:' '' clitest open col :
show 'clitest open :' '' clitest open :
show 'clitest open :80' 80 clitest open : 80
show 'clitest open col::' '' clitest open col ::
show 'clitest cd My' My clitest cd My
# Quoted and escaped words reach the program without the quoting.
show 'clitest open "col:' col: clitest open '"col:'
show 'clitest open a\ ' 'a\ ' clitest open 'a\ '
show 'clitest --color="al' al clitest --color = '"al'
show 'clitest open "' '' clitest open '"'
show "clitest open '" '' clitest open "'"
# The program typed as a path from the home folder.
show '~/clitest re' re '~/clitest' re
show '$HOME/clitest re' re '$HOME/clitest' re
show '"${HOME}/clitest" re' re '"${HOME}/clitest"' re
# The cursor inside a word: the text before it is completed.
COMP_LINE='clitest remxyz' COMP_POINT=10 COMP_WORDS=(clitest remxyz) COMP_CWORD=1 COMPREPLY=()
_clitest_cli_complete clitest re
printf '[%s]' "${COMPREPLY[@]}"; echo
`
	if err := os.Mkdir(filepath.Join(dir, "My Docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	// printf %q quotes by locale: in a UTF-8 locale bash leaves ’ as it
	// is and backslash-quotes the rest, in C it writes $'...'. Pin C so
	// the exact quoting below holds on any machine; CI runners default
	// to C.UTF-8 or en_US.UTF-8. TestShellBashUTF8 covers UTF-8.
	env = append(env, "LC_ALL=C")
	out := runShell(t, dir, env, "bash", "--norc", "--noprofile", "-c", script)
	bt := "`"
	want := `[remote]
[a\ b.txt][\$\(touch\ canary\)][\` + bt + `touch\ canary\` + bt + `][it\'s][semi\;colon][col:on][$'x\342\200\231;touch canary;\342\200\231b'][:8080][bang\!x][du\"q][back\\slash]
[always]
[auto][always][never]
[--format]
[on]
[8080]
[8080]
[]
[My\ Docs]
[col:on]
[a\ b.txt]
[always]
[a b.txt][\$(touch canary)][\` + bt + `touch canary\` + bt + `][it's][semi;colon][col:on][x’;touch canary;’b][:8080][bang"\!"x][du\"q][back\\slash]
[a b.txt][$(touch canary)][` + bt + `touch canary` + bt + `][it'\''s][semi;colon][col:on][x’;touch canary;’b][:8080][bang!x][du"q][back\slash]
[remote]
[remote]
[remote]
[remote]
`
	if out != want {
		t.Errorf("bash:\n%s\nwant:\n%s", out, want)
	}
}

// TestShellBashUTF8 checks the bash script in a UTF-8 locale, where
// printf %q quotes differently (and differently in bash 3.2 and 5): each
// candidate, read back the way the shell reads the command line, must
// give the program's value, and none may run as a command.
func TestShellBashUTF8(t *testing.T) {
	dir, env := shellEnv(t, "bash")
	loc := "C.UTF-8"
	if runtime.GOOS == "darwin" {
		loc = "en_US.UTF-8"
	}
	env = append(env, "LC_ALL="+loc)
	script := `eval "$(clitest completion bash)" || exit 1
COMP_LINE='clitest open '; COMP_POINT=${#COMP_LINE}; COMP_WORDS=(clitest open ''); COMP_CWORD=2; COMPREPLY=()
_clitest_cli_complete
for w in "${COMPREPLY[@]}"; do eval "v=$w"; printf '[%s]' "$v"; done
echo
`
	out := runShell(t, dir, env, "bash", "--norc", "--noprofile", "-c", script)
	want := "[a b.txt][$(touch canary)][`touch canary`][it's][semi;colon][col:on][x’;touch canary;’b][:8080][bang!x][du\"q][back\\slash]\n"
	if out != want {
		t.Errorf("bash in %s:\n%s\nwant:\n%s", loc, out, want)
	}
}

func TestShellZsh(t *testing.T) {
	dir, env := shellEnv(t, "zsh")
	// Stub the completion system: print what would be offered.
	script := `_describe() { local arr=${@[4]}; shift 4; print -r -- "describe ${(j:|:)${(P)arr}} $*" }
_files() { print -r -- "files $PREFIX $*" }
compset() { PREFIX=${PREFIX#*=} }
compdef() { :; }
source <(clitest completion zsh) || exit 1
typeset -A compstate
show() { words=("$@"); CURRENT=$#; PREFIX=${@[-1]}; _clitest_cli_complete }
show clitest re
show clitest open ''
show clitest --color=n
show clitest edit ''
show clitest completion ''
show clitest open --output=fi
show clitest cd ''
show '~/clitest' re
show '$HOME/clitest' re
show clitest open 'a\ '
# Inside an open quote zsh leaves it out of PREFIX.
words=(clitest open '"col:') CURRENT=3 PREFIX=col: compstate[quote]='"'
_clitest_cli_complete
words=(clitest open "'it") CURRENT=3 PREFIX=it compstate[quote]="'"
_clitest_cli_complete
`
	out := runShell(t, dir, env, "zsh", "-f", "-c", script)
	want := "describe remote:Manage remotes \n" +
		"describe a b.txt|$(touch canary)|`touch canary`|it's|semi;colon|col\\:on|x’;touch canary;’b|\\:8080|bang!x|du\"q|back\\\\slash \n" +
		"describe --color=never \n" +
		"files  \n" +
		"describe bash|zsh|fish|powershell \n" +
		"files fi \n" +
		"files  -/\n" +
		"describe remote:Manage remotes \n" +
		"describe remote:Manage remotes \n" +
		"describe a b.txt \n" +
		"describe col\\:on \n" +
		"describe it's \n"
	if out != want {
		t.Errorf("zsh:\n%s\nwant:\n%s", out, want)
	}
}

func TestShellFish(t *testing.T) {
	dir, env := shellEnv(t, "fish")
	script := `clitest completion fish | source
complete -C'clitest re'
echo sep
complete -C'clitest open '
echo sep
complete -C'clitest --color=n'
echo sep
complete -C'clitest open --output=fi'
echo sep
complete -C'clitest open "col:'
echo sep
complete -C"clitest open 'it"
echo sep
complete -C'clitest open a\\ '
echo sep
complete -C'~/clitest re'
echo sep
complete -C'$HOME/clitest re'
`
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out := runShell(t, dir, env, "fish", "--no-config", "-c", script)
	want := "remote\tManage remotes\nsep\n$(touch canary)\n:8080\na b.txt\nback\\slash\nbang!x\ncol:on\ndu\"q\nit's\nsemi;colon\nx’;touch canary;’b\n`touch canary`\nsep\n--color=never\nsep\n--output=file.txt\n" +
		"sep\ncol:on\nsep\nit's\nsep\na b.txt\nsep\nremote\tManage remotes\nsep\nremote\tManage remotes\n"
	if out != want {
		t.Errorf("fish:\n%s\nwant:\n%s", out, want)
	}
}

func TestShellPowerShell(t *testing.T) {
	dir, env := shellEnv(t, "pwsh")
	last := "clitest --color=n"
	if runtime.GOOS == "windows" {
		last = "clitest.exe --color=n" // both names are registered
	}
	script := `clitest completion powershell | Out-String | Invoke-Expression
foreach ($line in @('clitest re', 'clitest open ', '` + last + `', 'clitest open "col:', 'clitest open ''it', 'clitest open back', 'clitest open a` + "`" + ` ', 'clitest open --output=fi')) {
	(TabExpansion2 -inputScript $line -cursorColumn $line.Length).CompletionMatches | ForEach-Object { $_.CompletionText }
	'--'
}
`
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out := runShell(t, dir, env, "pwsh", "-NoProfile", "-NonInteractive", "-Command", script)
	out = strings.ReplaceAll(out, "\r\n", "\n")
	out = strings.ReplaceAll(out, `=.\`, "=./")
	want := "remote\n--\n'a b.txt'\n'$(touch canary)'\n'`touch canary`'\n'it''s'\n'semi;colon'\ncol:on\n'x’’;touch canary;’’b'\n:8080\n'bang!x'\n'du\"q'\n'back\\slash'\n--\n--color=never\n--\n" +
		"col:on\n--\n'it''s'\n--\n'back\\slash'\n--\n'a b.txt'\n--\n--output=./file.txt\n--\n"
	if out != want {
		t.Errorf("pwsh:\n%s\nwant:\n%s", out, want)
	}
}

func TestCleanControls(t *testing.T) {
	got := clean([]Completion{
		{Value: "ok", Description: "plain\x1b]0;t\x07 \x1b[31mred\x1b[m\x07"},
		{Value: "bad\x1b[2J"},
		{Value: "c1\u009b"},
		{Value: "inv\xff"},
		{Value: "del\x7f"},
	})
	if len(got) != 1 || got[0].Value != "ok" || got[0].Description != "plain red" {
		t.Errorf("got %q", got)
	}
	if e := escapeControls("flag provided but not defined: -\x1b]0;x\x07\xff"); e != `flag provided but not defined: -\x1b]0;x\a\xff` {
		t.Errorf("escapeControls: %q", e)
	}
}

func TestUsageErrorEscaped(t *testing.T) {
	e := &UsageError{Path: []string{"p"}, Err: errors.New("bad -\x1b[2J")}
	if got := e.Error(); got != `p: bad -\x1b[2J` {
		t.Errorf("got %q", got)
	}
}

func TestRunErrorEscaped(t *testing.T) {
	var errb bytes.Buffer
	root := &Command{Name: "p", Exec: func(context.Context, []string) error {
		return errors.New("open \x1b[2J: no\nsecond line")
	}}
	if code := run(context.Background(), root, nil, &Options{Name: "p\x1b]0;x\x07", Stderr: &errb}); code != 1 {
		t.Fatalf("code %d", code)
	}
	if got := errb.String(); got != "p\\x1b]0;x\\a: open \\x1b[2J: no\n  second line\n" {
		t.Errorf("got %q", got)
	}
}
