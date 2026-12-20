package editorconfig

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// coreCase is one test of editorconfig-core-test's CMakeLists.txt files.
type coreCase struct {
	dir, cmd, name, ecFile, src, regex string
}

// coreArgs splits the arguments of a CMake command the way CMake does
// for the forms these files use: quoted arguments with escapes, and
// unquoted ones ending at white space or ')'.
func coreArgs(s string) (args []string, rest string) {
	unescape := func(c byte) string {
		switch c {
		case 't':
			return "\t"
		case 'n':
			return "\n"
		case 'r':
			return "\r"
		}
		return string(c)
	}
	i := 0
	for i < len(s) {
		switch c := s[i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == ')':
			return args, s[i+1:]
		case c == '"':
			var b strings.Builder
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) {
					i++
					b.WriteString(unescape(s[i]))
					continue
				}
				b.WriteByte(s[i])
			}
			i++
			args = append(args, b.String())
		default:
			var b strings.Builder
			for ; i < len(s) && !strings.ContainsRune(" \t\r\n)", rune(s[i])); i++ {
				if s[i] == '\\' && i+1 < len(s) {
					i++
					b.WriteString(unescape(s[i]))
					continue
				}
				b.WriteByte(s[i])
			}
			args = append(args, b.String())
		}
	}
	return args, ""
}

func loadCoreCases(t *testing.T) []coreCase {
	t.Helper()
	cmdRE := regexp.MustCompile(`\b(new_ec_test\w*)\(`)
	var cases []coreCase
	for _, dir := range []string{"glob", "parser", "properties", "filetree"} {
		data, err := os.ReadFile("testdata/core-test/" + dir + "/CMakeLists.txt")
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, l := range strings.Split(string(data), "\n") {
			if !strings.HasPrefix(strings.TrimSpace(l), "#") {
				lines = append(lines, l)
			}
		}
		s := strings.Join(lines, "\n")
		for {
			m := cmdRE.FindStringSubmatchIndex(s)
			if m == nil {
				break
			}
			cmd := s[m[2]:m[3]]
			var args []string
			args, s = coreArgs(s[m[1]:])
			if len(args) < 4 {
				t.Fatalf("%s: %s%q: too few arguments", dir, cmd, args)
			}
			cases = append(cases, coreCase{dir, cmd, args[0], args[1], args[2], args[3]})
		}
	}
	return cases
}

// TestCoreTests runs the EditorConfig core tests (glob, parser,
// properties, filetree) from editorconfig-core-test, vendored in
// testdata/core-test, the way the reference cores are run: the result
// for each file, printed as "key=value" lines, must match the test's
// regular expression.
func TestCoreTests(t *testing.T) {
	cases := loadCoreCases(t)
	if len(cases) < 180 {
		t.Fatalf("read only %d core tests", len(cases))
	}
	fsys := os.DirFS("testdata/core-test")
	ran := 0
	for _, c := range cases {
		t.Run(c.dir+"/"+c.name, func(t *testing.T) {
			switch {
			case c.cmd == "new_ec_test_version":
				t.Skip("tests the behaviour of an older spec version (-b)")
			case c.cmd == "new_ec_test_full_ec_file_path" || strings.Contains(c.src, "${"):
				t.Skip("tests the command line's path handling")
			}
			ran++
			props, err := FindFS(fsys, c.dir+"/"+c.src, &Options{FileName: c.ecFile})
			if err != nil {
				t.Fatal(err)
			}
			var lines []string
			for k, v := range props {
				lines = append(lines, k+"="+v)
			}
			sort.Strings(lines)
			out := strings.Join(lines, "\n")
			if len(lines) > 0 {
				out += "\n"
			}
			pattern := c.regex
			if c.cmd == "new_ec_test_multiline" {
				// ec_sort.cmake sorts the lines, the trailing empty
				// one included, and the test allows leading newlines.
				l := strings.Split(out, "\n")
				sort.Strings(l)
				out = strings.Join(l, "\n")
				pattern = "^[\r\n]*" + pattern + "$"
			}
			// CMake reads "[\]" as a class holding a backslash.
			pattern = strings.ReplaceAll(pattern, `[\]`, `[\\]`)
			re, err := regexp.Compile(pattern)
			if err != nil {
				t.Fatalf("regex %q: %v", pattern, err)
			}
			if !re.MatchString(out) {
				t.Errorf("file %q with %s:\n got %q\nwant %q", c.src, c.ecFile, out, c.regex)
			}
		})
	}
	t.Logf("%d core tests read, %d run", len(cases), ran)
}
