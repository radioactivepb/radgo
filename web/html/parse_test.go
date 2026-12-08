package html

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type treeTest struct {
	file, data, fragment, want string
	script                     int // 0 both, 1 on only, -1 off only
}

func loadTreeTests(t testing.TB) []treeTest {
	files, _ := filepath.Glob("testdata/tree/*.dat")
	// scripted_*.dat need a script engine.
	for i := 0; i < len(files); i++ {
		if strings.HasPrefix(filepath.Base(files[i]), "scripted_") {
			files = append(files[:i], files[i+1:]...)
			i--
		}
	}
	if len(files) == 0 {
		t.Fatal("no .dat files")
	}
	var out []treeTest
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, chunk := range strings.Split("\n"+s, "\n#data\n")[1:] {
			tc := treeTest{file: filepath.Base(f)}
			sections := map[string]string{}
			cur := "data"
			var lines []string
			flush := func() { sections[cur] = strings.Join(lines, "\n") }
			for _, line := range strings.Split(chunk, "\n") {
				if strings.HasPrefix(line, "#") && (cur != "document" || len(lines) > 0 && lines[len(lines)-1] == "") {
					switch line {
					case "#errors", "#new-errors", "#document-fragment", "#script-off", "#script-on", "#document", "#description":
						flush()
						cur, lines = line[1:], nil
						continue
					}
				}
				lines = append(lines, line)
			}
			flush()
			tc.data = sections["data"]
			tc.fragment = strings.TrimSpace(sections["document-fragment"])
			tc.want = strings.TrimRight(sections["document"], "\n")
			if _, ok := sections["script-off"]; ok {
				tc.script = -1
			}
			if _, ok := sections["script-on"]; ok {
				tc.script = 1
			}
			out = append(out, tc)
		}
	}
	return out
}

func runTreeTest(tc treeTest, scripting bool) string {
	o := Parser{ScriptingDisabled: !scripting}
	var b strings.Builder
	if tc.fragment != "" {
		ns, name := HTMLNS, tc.fragment
		if s, ok := strings.CutPrefix(name, "svg "); ok {
			ns, name = SVGNS, s
		} else if s, ok := strings.CutPrefix(name, "math "); ok {
			ns, name = MathMLNS, s
		}
		ctx := &Node{Type: ElementNode, Data: name, Namespace: ns}
		for _, n := range o.ParseFragment(tc.data, ctx) {
			dumpTree(&b, n, 0)
		}
	} else {
		doc := o.ParseString(tc.data)
		for c := doc.FirstChild; c != nil; c = c.NextSibling {
			dumpTree(&b, c, 0)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// TestTreeConstruction runs the html5lib tree-construction tests that
// web-platform-tests maintains (testdata/tree, from
// wpt/html/syntax/parsing/resources). Parse errors are not compared.
func TestTreeConstruction(t *testing.T) {
	tests := loadTreeTests(t)
	pass, fail := 0, 0
	for _, tc := range tests {
		for _, scripting := range []bool{true, false} {
			if tc.script == 1 && !scripting || tc.script == -1 && scripting || tc.script == 0 && !scripting {
				continue
			}
			got := runTreeTest(tc, scripting)
			if got != tc.want {
				fail++
				if fail <= 40 {
					t.Errorf("%s: %q (fragment %q, scripting %v)\n--- got\n%s\n--- want\n%s", tc.file, tc.data, tc.fragment, scripting, got, tc.want)
				}
			} else {
				pass++
			}
		}
	}
	t.Logf("%d passed, %d failed", pass, fail)
}
