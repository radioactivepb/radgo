package yaml

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// eventString formats an event as yaml-test-suite's test.event lines do.
func eventString(e event) string {
	var b strings.Builder
	props := func() {
		if e.anchor != "" {
			b.WriteString(" &" + e.anchor)
		}
		if e.tag != "" {
			b.WriteString(" <" + e.tag + ">")
		}
	}
	switch e.typ {
	case eStreamStart:
		return "+STR"
	case eStreamEnd:
		return "-STR"
	case eDocumentStart:
		if !e.implicit {
			return "+DOC ---"
		}
		return "+DOC"
	case eDocumentEnd:
		if !e.implicit {
			return "-DOC ..."
		}
		return "-DOC"
	case eMappingStart:
		b.WriteString("+MAP")
		if e.flow {
			b.WriteString(" {}")
		}
		props()
	case eMappingEnd:
		return "-MAP"
	case eSequenceStart:
		b.WriteString("+SEQ")
		if e.flow {
			b.WriteString(" []")
		}
		props()
	case eSequenceEnd:
		return "-SEQ"
	case eAlias:
		return "=ALI *" + e.anchor
	case eScalar:
		b.WriteString("=VAL")
		props()
		b.WriteByte(' ')
		b.WriteByte(" :'\"|>"[e.style])
		r := strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\t", "\\t", "\b", "\\b", "\r", "\\r")
		b.WriteString(r.Replace(e.value))
	}
	return b.String()
}

type suiteCase struct {
	name  string
	dir   string
	input []byte
	fail  bool
}

// suiteCases lists the yaml-test-suite cases: from the directory in
// YAML_TEST_SUITE, or else from testdata/yaml-test-suite.tar.gz (the
// suite's "data" branch at 6ad3d2c, MIT licensed).
func suiteCases(t *testing.T) []suiteCase {
	root := os.Getenv("YAML_TEST_SUITE")
	if root == "" {
		root = t.TempDir()
		f, err := os.Open("testdata/yaml-test-suite.tar.gz")
		if err != nil {
			t.Skip("yaml-test-suite not found")
		}
		defer f.Close()
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		tr := tar.NewReader(zr)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Clean(h.Name)
			if h.Typeflag != tar.TypeReg || strings.HasPrefix(name, "..") || filepath.IsAbs(name) {
				continue
			}
			b, _ := io.ReadAll(tr)
			dst := filepath.Join(root, name)
			os.MkdirAll(filepath.Dir(dst), 0o755)
			if err := os.WriteFile(dst, b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	var cases []suiteCase
	filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.Name() != "in.yaml" {
			return nil
		}
		dir := filepath.Dir(path)
		in, _ := os.ReadFile(path)
		_, ferr := os.Stat(filepath.Join(dir, "error"))
		name, _ := filepath.Rel(root, dir)
		cases = append(cases, suiteCase{name: name, dir: dir, input: in, fail: ferr == nil})
		return nil
	})
	if len(cases) == 0 {
		t.Skip("yaml-test-suite not found")
	}
	return cases
}

func TestSuiteEvents(t *testing.T) {
	pass, total := 0, 0
	for _, c := range suiteCases(t) {
		total++
		evs, err := parseEvents(c.input)
		if c.fail {
			if err == nil {
				t.Errorf("%s: parsed, want error\n%s", c.name, c.input)
				continue
			}
			pass++
			continue
		}
		want, _ := os.ReadFile(filepath.Join(c.dir, "test.event"))
		if err != nil {
			t.Errorf("%s: %v\n%s", c.name, err, c.input)
			continue
		}
		var got []string
		for _, e := range evs {
			got = append(got, eventString(e))
		}
		g := strings.Join(got, "\n") + "\n"
		if g != string(want) {
			t.Errorf("%s: events differ\ninput:\n%s\ngot:\n%swant:\n%s", c.name, c.input, g, want)
			continue
		}
		pass++
	}
	t.Logf("%d of %d cases pass", pass, total)
}
