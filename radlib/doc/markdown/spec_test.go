package markdown

import (
	"os"
	"strings"
	"testing"
)

type specExample struct {
	n          int
	section    string
	md, html   string
	extensions string
}

func readSpec(t *testing.T, name string) []specExample {
	data, err := os.ReadFile(name)
	if err != nil {
		t.Skip(err)
	}
	return readSpecData(string(data))
}

// readSpecData splits a spec file into its examples.
func readSpecData(data string) []specExample {
	var out []specExample
	state := 0
	var md, html strings.Builder
	var ext, section string
	n := 0
	fence := strings.Repeat("`", 32)
	for _, l := range strings.Split(data, "\n") {
		switch state {
		case 0:
			if strings.HasPrefix(l, fence+" example") {
				state = 1
				ext = strings.TrimSpace(strings.TrimPrefix(l, fence+" example"))
				md.Reset()
				html.Reset()
			} else if strings.HasPrefix(l, "#") {
				section = strings.TrimSpace(strings.TrimLeft(l, "#"))
			}
		case 1:
			if l == "." {
				state = 2
			} else {
				md.WriteString(l + "\n")
			}
		case 2:
			if l == fence {
				n++
				r := strings.NewReplacer("→", "\t")
				out = append(out, specExample{n, section, r.Replace(md.String()), r.Replace(html.String()), ext})
				state = 0
			} else {
				html.WriteString(l + "\n")
			}
		}
	}
	return out
}

func runSpec(t *testing.T, file string, opt func(specExample) *Options, skip map[int]string) {
	ex := readSpec(t, file)
	pass, fail := 0, 0
	for _, e := range ex {
		if e.html == "<IGNORE>\n" {
			ToHTML([]byte(e.md), opt(e)) // must not crash
			continue
		}
		if why, ok := skip[e.n]; ok {
			_ = why
			continue
		}
		got := string(ToHTML([]byte(e.md), opt(e)))
		if got != e.html {
			fail++
			if fail <= 40 {
				t.Errorf("%s example %d (%s):\n%q\ngot  %q\nwant %q", file, e.n, e.section, e.md, got, e.html)
			}
		} else {
			pass++
		}
	}
	t.Logf("%s: %d passed, %d failed, %d skipped", file, pass, fail, len(skip))
}

func TestCommonMarkSpec(t *testing.T) {
	runSpec(t, "testdata/spec.txt", func(specExample) *Options { return &CommonMark }, nil)
}

// gfmOptions enables only the extensions an example names, as
// cmark-gfm's spec runner does.
func gfmOptions(e specExample) *Options {
	o := Options{}
	for _, x := range strings.Fields(e.extensions) {
		switch x {
		case "table":
			o.Tables = true
		case "strikethrough":
			o.Strikethrough = true
		case "autolink":
			o.Autolinks = true
		case "tagfilter":
			o.TagFilter = true
		case "tasklist":
			o.TaskLists = true
		case "footnotes":
			o.Footnotes = true
		}
	}
	return &o
}

func TestGFMSpec(t *testing.T) {
	runSpec(t, "testdata/gfm-spec.txt", gfmOptions, gfmSpecSkips)
}

// gfmSpecSkips are GFM spec examples this package deliberately differs
// from. The task list examples show GitHub's sanitized HTML and carry no
// extension tag; cmark-gfm's own output, which extensions.txt checks, is
// what this package writes. The emphasis examples show GitHub collapsing
// directly nested <strong> elements, which neither CommonMark 0.31.2 nor
// cmark-gfm does.
var gfmSpecSkips = map[int]string{
	279: "task list HTML", 280: "task list HTML",
	398: "nested strong", 426: "nested strong", 434: "nested strong", 435: "nested strong",
	436: "nested strong", 473: "nested strong", 474: "nested strong", 475: "nested strong", 477: "nested strong",
}

func TestExtensions(t *testing.T) {
	all := func(specExample) *Options { o := GFM; o.TagFilter = true; return &o }
	runSpec(t, "testdata/extensions.txt", all, nil)
	runSpec(t, "testdata/regression.txt", gfmOptions, nil)
}
