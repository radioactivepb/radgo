package assoc

import "testing"

func TestWinOpenTarget(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"https://example.org/a?b=c&d=%20#e", "https://example.org/a?b=c&d=%20#e"},
		{"https://example.org/a b", "https://example.org/a%20b"},
		{`mailto:a@example.org" /x "b`, "mailto:a@example.org%22%20/x%20%22b"},
		{`example:a\b\\`, `example:a\b%5C%5C`},
		{"example:a\x7f", "example:a%7F"},
		{"https://example.org/ä", "https://example.org/ä"},
		{"ms-settings:defaultapps", "ms-settings:defaultapps"},
		{"shell:Common Start Menu", "shell:Common Start Menu"},
		{"file:///C:/My Files/a%20b.txt", "file:///C:/My Files/a%20b.txt"},
		{`C:\My Files\a.txt`, `C:\My Files\a.txt`},
		{`C:\My Files\`, `C:\My Files\`},
		{`\\server\share\a b.txt`, `\\server\share\a b.txt`},
		{`a b.txt`, `a b.txt`},
	} {
		if got, err := winOpenTarget(c.in); err != nil || got != c.want {
			t.Errorf("winOpenTarget(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{
		"", "a\x00b", "https://example.org/\n", "example:\tx",
		`C:\a" b`, `file:///C:/a" b`, `shell:a" b`, ` mailto:a" b`,
	} {
		if got, err := winOpenTarget(in); err == nil {
			t.Errorf("winOpenTarget(%q) = %q, want an error", in, got)
		}
	}
}

func TestWinCheckSibling(t *testing.T) {
	files := map[string]bool{ // path to "is a folder"
		`C:\d\report`: false, `C:\d\report.exe`: false,
		`C:\d\plain`:      false,
		`C:\d\a.pdf`:      false,
		`C:\d\a.pdf .cmd`: false,
		`C:\d\v1.2 notes`: false, `C:\d\v1.2 notes.lnk`: false,
		`C:\d\app`: true, `C:\d\app.exe`: false,
		`C:\d\lib`: true, `C:\d\lib.com`: true,
		`C:\d\tool.exe`: false,
		`C:\50%\report`: false, `C:\50%\report.exe`: false,
	}
	stat := func(p string) (exists, dir bool) { dir, exists = files[p]; return exists, dir }
	for _, c := range []struct{ in, want string }{ // want "" is a refusal
		{`C:\d\report`, ""},
		{`file:///C:/d/report`, ""},
		{`C:\50%\report`, ""},
		{`file:///C:/50%25/report`, ""},
		{`file:///C:/50%/report`, ""},
		{`file://C:/50%/report`, ""},
		{`file://C:\50%\report`, ""},
		{`file:C:\50%\report`, ""},
		{`file:///C|/50%25/report`, ""},
		{`file:\\\C:\50%\report`, ""},
		{`C:\d\a.pdf `, ""},
		{`C:\d\v1.2 notes`, ""},
		{`C:\d\plain`, `C:\d\plain`},
		{`C:\d\a.pdf`, `C:\d\a.pdf`},
		{`C:\d\report.exe`, `C:\d\report.exe`},
		{`C:\d\app`, `C:\d\app\`},
		{`file:///C:/d/app`, `C:\d\app\`},
		{`C:\d\app\`, `C:\d\app\`},
		{`C:\d\lib`, `C:\d\lib`},
		{`C:\d\tool`, `C:\d\tool`}, // not a file: names the program
		{"notepad", "notepad"},
		{"https://example.org/report", "https://example.org/report"},
	} {
		got, err := winCheckSibling(c.in, stat)
		if got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("winCheckSibling(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}
