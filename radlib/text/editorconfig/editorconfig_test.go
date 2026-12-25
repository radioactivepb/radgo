package editorconfig

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestMatchSyntax(t *testing.T) {
	tests := []struct {
		glob, name string
		want       bool
	}{
		// No '/': any depth. With '/': relative, leading '/' optional.
		{"*.go", "x.go", true},
		{"*.go", "a/b/x.go", true},
		{"src/*.go", "src/x.go", true},
		{"/src/*.go", "src/x.go", true},
		{"src/*.go", "lib/src/x.go", false},
		{"src/*.go", "src/a/x.go", false},
		{"src/**.go", "src/a/x.go", true},
		{"a/**/b", "a/b", true},
		{"a/**/b", "a/x/y/b", true},
		{"**/b", "b", false}, // as in the cores: "**/" needs a '/'
		{"**/b", "a/b", true},
		// Escapes make any character literal (the cores ignore the
		// backslash before '*', '?', '[' and '{').
		{`\*.c`, "*.c", true},
		{`\*.c`, "x.c", false},
		{`\?`, "?", true},
		{`\?`, "x", false},
		{`\[ab].c`, "[ab].c", true},
		{`\[ab].c`, "a.c", false},
		{`\{a,b}`, "{a,b}", true},
		{`\{a,b}`, "a", false},
		// '[' up to an unescaped '/' before the ']' is literal, '*'
		// included (the bracketSlash case).
		{"a[*/]b", "a[*/]b", true},
		{"a[*/]b", "ax/]b", false},
		{"a[*/]b", "a/b", false},
		// A run of '{' with no ',' or '}' is literal (and linear).
		{strings.Repeat("{", 3000) + "a", strings.Repeat("{", 3000) + "a", true},
		// Brackets.
		{"[*?].c", "*.c", true},
		{"[*?].c", "x.c", false},
		{"[a-c-e]", "-", true},
		{"[a-c-e]", "e", true},
		{"[a-c-e]", "d", false},
		{"a[!b]c", "a/c", false}, // a negated set never matches '/'
		{"[!a]x", "a/bx", true},
		{"x[!a]y", "x/y", false},
		{"[ab", "[ab", true},       // no ']': literal
		{"[]", "[]", true},         // empty set: literal
		{"[!]", "[!]", true},       // empty set: literal
		{"a[*/]b", "a[*/]b", true}, // '/' before ']': literal up to the '/'
		{"a[*/]b", "ax/]b", false},
		{"[z-a]", "z", false}, // reversed range: matches nothing
		{"[z-a]", "[z-a]", false},
		// Braces.
		{"{a,b}{c,d}", "bd", true},
		{"x{,y}", "x", true},
		{"{a,b", "{a,b", true},
		{"}{a,b", "a", false}, // counts match, order does not: never matches
		{"{1..3}", "2", true},
		{"{1..3}", "+2", true}, // as core-py; editorconfig-vim reads "+2" as 0
		{"{1..3}", "02", false},
		{"{1..3}", "0", false},
		{"{0..3}", "0", false}, // a leading zero, as in core-py
		{"{-3..-1}", "-2", true},
		{"{-3..-1}", "-4", false},
		{"{3..1}", "2", false},
		{"{0..99999999999999999999999}", "12345678901234567890", true},
		{"{1..3}", "99999999999999999999999", false},
		{"x{a1..3}", "xa2", false}, // the range must be the whole content
		{"x{a1..3}", "x{a1..3}", true},
		{"f{1..3}-{a,{5..6}}", "f2-6", true},
		{"f{1..3}-{a,{5..6}}", "f2-a", true},
		{"f{1..3}-{a,{5..6}}", "f2-7", false},
		// Unicode and odd characters.
		{"中文.txt", "中文.txt", true},
		{"??.txt", "中文.txt", true},
		{"a.(b|c)+", "a.(b|c)+", true},
		{"a.(b|c)+", "a.b", false},
		{"a$^", "a$^", true},
		// The cores drop the backslash of "\#" and "\;".
		{`x\#y`, "x#y", true},
		{`x\;y`, "x;y", true},
		{strings.Repeat("a", 4097), strings.Repeat("a", 4097), false},
		{strings.Repeat("a", 4096), strings.Repeat("a", 4096), true},
	}
	for _, tt := range tests {
		if got := Match(tt.glob, tt.name); got != tt.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tt.glob, tt.name, got, tt.want)
		}
	}
}

func TestParseLines(t *testing.T) {
	src := "\xef\xbb\xbf; comment\n" +
		"root = TRUE\r\n" +
		"stray = ignored\n" +
		"this line is not a pair\n" +
		"[*]\n" +
		"  # indented comment\n" +
		"  Key = A ; not a comment  \n" +
		"=no key\n" +
		"empty =\n" +
		"[*.go] trailing junk\n" +
		"key = go\n" +
		"[]\n" +
		"[a#b]\n" +
		"after = header-like line\n" +
		strings.Repeat("k", 1025) + " = long key\n" +
		"long = " + strings.Repeat("v", 4097) + "\n"
	f := parse([]byte(src))
	if !f.root {
		t.Error("root not read")
	}
	// "[]" and "[a#b]" are invalid headers: each starts a section that
	// matches nothing, so "after" does not land in [*.go].
	if len(f.sections) != 4 {
		t.Fatalf("%d sections, want 4: %+v", len(f.sections), f.sections)
	}
	want := []pair{{"key", "A ; not a comment"}, {"empty", ""}}
	if !reflect.DeepEqual(f.sections[0].pairs, want) {
		t.Errorf("[*] pairs %q, want %q", f.sections[0].pairs, want)
	}
	want = []pair{{"key", "go"}}
	if f.sections[1].glob != "*.go" || !reflect.DeepEqual(f.sections[1].pairs, want) {
		t.Errorf("second section %q %q, want *.go %q", f.sections[1].glob, f.sections[1].pairs, want)
	}
	want = []pair{{"after", "header-like line"}}
	if !reflect.DeepEqual(f.sections[3].pairs, want) {
		t.Errorf("[a#b] pairs %q, want %q", f.sections[3].pairs, want)
	}
	props := Properties{}
	f.apply(props, "x.go")
	if _, ok := props["after"]; ok || props["key"] != "go" {
		t.Errorf("x.go properties %v: want key=go and no after", props)
	}
}

func TestSectionName(t *testing.T) {
	tests := []struct {
		line, name string
		ok         bool
	}{
		{"[a]", "a", true},
		{"[[ab]].g]", "[ab]].g", true},
		{`[a\]b]`, `a\]b`, true},
		{`[a\]]`, `a\]`, true},
		{`[a\]`, "", false},
		{"[a] ; c", "a", true},
		{"[a;b]", "", false},
		{`[a\;b]`, `a\;b`, true},
		{"[]", "", false},
		{"[]]", "]", true},
		{"[", "", false},
	}
	for _, tt := range tests {
		name, ok := sectionName(tt.line)
		if name != tt.name || ok != tt.ok {
			t.Errorf("sectionName(%q) = %q, %v, want %q, %v", tt.line, name, ok, tt.name, tt.ok)
		}
	}
}

func TestFindFSPrecedence(t *testing.T) {
	fsys := fstest.MapFS{
		".editorconfig": {Data: []byte("root = true\n[*]\nindent_style = tab\nend_of_line = LF\n" +
			"[*.go]\nindent_size = 8\n[src/*.go]\nx = top\n")},
		"src/.editorconfig": {Data: []byte("[*.go]\nindent_style = space\nindent_size = 4\n" +
			"[*.go]\nindent_size = 2\n[*]\ncharset = unset\n")},
		"src/deep/.editorconfig":  {Data: []byte("[*]\ntrim_trailing_whitespace = TRUE\n")},
		"other/.editorconfig":     {Data: []byte("root = true\n[*]\ninsert_final_newline = true\n")},
		"other/sub/.editorconfig": {Data: []byte("root=false\n")},
		"dir.go/.editorconfig":    {Mode: fs.ModeDir},
	}
	tests := []struct {
		name string
		want Properties
	}{
		{"main.go", Properties{"indent_style": "tab", "end_of_line": "lf", "indent_size": "8", "tab_width": "8"}},
		{"src/x.go", Properties{"indent_style": "space", "end_of_line": "lf", "indent_size": "2", "tab_width": "2",
			"x": "top", "charset": "unset"}},
		{"src/deep/y.go", Properties{"indent_style": "space", "end_of_line": "lf", "indent_size": "2", "tab_width": "2",
			"charset": "unset", "trim_trailing_whitespace": "true"}},
		{"other/sub/z.txt", Properties{"insert_final_newline": "true"}},
		{"dir.go/a.txt", Properties{"indent_style": "tab", "end_of_line": "lf", "indent_size": "tab"}},
	}
	for _, tt := range tests {
		got, err := FindFS(fsys, tt.name, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("FindFS(%q)\n got %v\nwant %v", tt.name, got, tt.want)
		}
	}
	for _, bad := range []string{"", ".", "/abs", "a/../b"} {
		if _, err := FindFS(fsys, bad, nil); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("FindFS(%q) error %v, want fs.ErrInvalid", bad, err)
		}
	}
}

func TestFindTooLarge(t *testing.T) {
	fsys := fstest.MapFS{
		".editorconfig":   {Data: []byte("[*]\nk = " + strings.Repeat("v", 100) + "\n")},
		"a/.editorconfig": {Data: []byte("[*]\nk = small\n")},
	}
	if _, err := FindFS(fsys, "a/x", &Options{MaxFileSize: 50}); !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), ".editorconfig") {
		t.Errorf("error %v, want ErrTooLarge naming the file", err)
	}
	if _, err := FindFS(fsys, "a/x", &Options{MaxFileSize: 200}); err != nil {
		t.Error(err)
	}
}

func TestFind(t *testing.T) {
	root := t.TempDir()
	write := func(name, data string) {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// root = true at the top keeps Find from reading the real parents.
	write(".editorconfig", "root = true\n[*]\nindent_size = 3\n[sub/*.c]\nend_of_line = crlf\n")
	write("sub/.editorconfig", "[*.c]\nindent_style = space\n")
	write("special[dir/.editorconfig", "[*]\nx = y\n")
	got, err := Find(filepath.Join(root, "sub", "new.c"), nil) // need not exist
	if err != nil {
		t.Fatal(err)
	}
	want := Properties{"indent_size": "3", "tab_width": "3", "indent_style": "space", "end_of_line": "crlf"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Find got %v, want %v", got, want)
	}
	got, err = Find(filepath.Join(root, "special[dir", "a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got["x"] != "y" {
		t.Errorf("special dir: got %v", got)
	}
	// A relative path is resolved against the current directory.
	t.Chdir(root)
	got, err = Find(filepath.Join("sub", "x.c"), nil)
	if err != nil || got["indent_style"] != "space" {
		t.Errorf("relative path: %v, %v", got, err)
	}
	write("big/.editorconfig", strings.Repeat("#", 300))
	if _, err := Find(filepath.Join(root, "big", "x"), &Options{MaxFileSize: 100}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("error %v, want ErrTooLarge", err)
	}
	// Another file name, and a directory named like the file.
	write("alt/.ec", "[*]\nalt = 1\n")
	if err := os.Mkdir(filepath.Join(root, "alt", ".editorconfig"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = Find(filepath.Join(root, "alt", "x"), &Options{FileName: ".ec"})
	if err != nil || got["alt"] != "1" || got["indent_size"] != "" {
		t.Errorf("FileName: %v, %v", got, err)
	}
	got, err = Find(filepath.Join(root, "alt", "x"), nil)
	if err != nil || got["indent_size"] != "3" {
		t.Errorf("directory named .editorconfig: %v, %v", got, err)
	}
}

func TestSettings(t *testing.T) {
	tests := []struct {
		p    Properties
		want Settings
	}{
		{Properties{}, Settings{}},
		{Properties{"indent_style": "Space", "indent_size": "4", "tab_width": "8", "end_of_line": "CRLF",
			"charset": "utf-8-bom", "trim_trailing_whitespace": "true", "insert_final_newline": "FALSE",
			"max_line_length": "100"},
			Settings{"space", 4, 8, "crlf", "utf-8-bom", True, False, 100}},
		{Properties{"indent_style": "tab", "indent_size": "tab", "tab_width": "5"}, Settings{IndentStyle: "tab", IndentSize: 5, TabWidth: 5}},
		{Properties{"indent_style": "tab", "indent_size": "tab"}, Settings{IndentStyle: "tab"}},
		{Properties{"indent_style": "unset", "indent_size": "unset", "charset": "unset",
			"trim_trailing_whitespace": "unset", "max_line_length": "off"}, Settings{}},
		{Properties{"indent_style": "spaces", "indent_size": "-1", "tab_width": "65537", "end_of_line": "\r\n",
			"charset": "utf-32", "insert_final_newline": "yes", "max_line_length": "1e3"}, Settings{}},
		{Properties{"tab_width": "65536"}, Settings{TabWidth: 65536}},
	}
	for _, tt := range tests {
		if got := tt.p.Settings(); got != tt.want {
			t.Errorf("%v.Settings()\n got %+v\nwant %+v", tt.p, got, tt.want)
		}
	}
	if True.String() != "true" || False.String() != "false" || Unset.String() != "unset" {
		t.Error("Bool.String")
	}
}

// FuzzEditorConfig checks that no file or glob panics, hangs or makes
// Find fail, and that Match agrees with itself on a literal name.
func FuzzEditorConfig(f *testing.F) {
	f.Add([]byte("root=true\n[*.{a,b}]\nk=v\n[{1..3}]\nn=1\n"), "x.a")
	f.Add([]byte("[[ab]].g]\nk=v\n[a[/b]\nk=w\n"), "a[/b")
	f.Add([]byte("[{{,b,c{d}.i]\nk=v\n[}{a,b]\nk=1\n"), "{{,b,c{d}.i")
	f.Add([]byte("[\\\\\\{\\[*]\nk=v\n"), "\\{[x")
	f.Fuzz(func(t *testing.T, data []byte, name string) {
		if !fs.ValidPath(name) || name == "." {
			return
		}
		fsys := fstest.MapFS{".editorconfig": {Data: data}}
		if _, err := FindFS(fsys, name, nil); err != nil {
			t.Fatal(err)
		}
		glob := string(data)
		if len(glob) > 200 {
			glob = glob[:200]
		}
		Match(glob, name)
		Match(name, name)
	})
}
