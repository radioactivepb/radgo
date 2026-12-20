package editorconfig_test

import (
	"fmt"
	"testing/fstest"

	"git.radon.win/radon/radgo/radlib/text/editorconfig"
)

func ExampleFindFS() {
	// A project tree; os.DirFS gives the same for a real directory, and
	// Find takes an operating system path instead.
	fsys := fstest.MapFS{
		".editorconfig": {Data: []byte(`root = true

[*]
end_of_line = lf
insert_final_newline = true

[*.{go,mod}]
indent_style = tab

[docs/**.md]
indent_style = space
indent_size = 2
max_line_length = 80
`)},
		"internal/.editorconfig": {Data: []byte("[*.go]\ntab_width = 4\n")},
	}
	for _, name := range []string{"internal/x/x.go", "docs/guide/intro.md"} {
		props, err := editorconfig.FindFS(fsys, name, nil)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Printf("%s: %+v\n", name, props.Settings())
	}
	// Output:
	// internal/x/x.go: {IndentStyle:tab IndentSize:4 TabWidth:4 EndOfLine:lf Charset: TrimTrailingWhitespace:unset InsertFinalNewline:true MaxLineLength:0}
	// docs/guide/intro.md: {IndentStyle:space IndentSize:2 TabWidth:2 EndOfLine:lf Charset: TrimTrailingWhitespace:unset InsertFinalNewline:true MaxLineLength:80}
}

func ExampleMatch() {
	fmt.Println(editorconfig.Match("*.{js,ts}", "src/app.ts"))            // no '/': any depth
	fmt.Println(editorconfig.Match("/lib/*.js", "lib/a.js"))              // relative to the file's directory
	fmt.Println(editorconfig.Match("/lib/*.js", "src/lib/a.js"))          // ... and anchored there
	fmt.Println(editorconfig.Match("chapter{1..12}.txt", "chapter7.txt")) // numeric range
	// Output:
	// true
	// true
	// false
	// true
}

func ExampleProperties() {
	props := editorconfig.Properties{"indent_style": "tab", "indent_size": "unset", "spelling_language": "en-US"}
	s := props.Settings()
	fmt.Println(s.IndentStyle, s.IndentSize, props["spelling_language"])
	// Output:
	// tab 0 en-US
}
