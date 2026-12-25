package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The files in testdata can be read, and give one of three kinds of reasons.
func TestResults(t *testing.T) {
	for suite, sample := range map[string]string{
		"esctest": "BSTests.test_BS_ReverseWrapGoesToBottom", "kitty": "screen.test_zwj/0", "vttest": "7/1",
	} {
		k, err := readResults(suite)
		if err != nil {
			t.Errorf("%s: %v", suite, err)
		}
		if k[sample] == "" {
			t.Errorf("%s: nothing on %s", suite, sample)
		}
		for name, reason := range k {
			if kind, _, _ := strings.Cut(reason, ":"); kind != "on purpose" && kind != "not supported" && kind != "the tool" && kind != "xterm" {
				t.Errorf("%s: %s has the reason %q", suite, name, reason)
			}
		}
	}
	for _, bad := range []string{"\ta b\n", "x\n\ta\ny\n\ta\n"} {
		if _, err := parseResults(bad); err == nil {
			t.Errorf("%q is taken", bad)
		}
	}
}

func TestCompare(t *testing.T) {
	k, err := parseResults("# comment\n\non purpose: one\n\ta b\n\tc\n")
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]result{"a": fail, "b": pass, "d": pass, "e": fail}
	for only, want := range map[string]string{
		"":     "[b is now right (on purpose: one) e now fails c did not run (on purpose: one)]",
		"[ad]": "[]",
	} {
		if got := fmt.Sprint(k.compare(all, regexp.MustCompile(only))); got != want {
			t.Errorf("%q: %s, want %s", only, got, want)
		}
	}
}

func TestParseEsctest(t *testing.T) {
	log := "Run test: A.a\nsomething\nPassed.\nRun test: A.b\n*** TEST A.b FAILED:\nPassed.\n" +
		"Run test: A.c\nFails as expected: xterm has a bug\nRun test: A.d\nSkipped because of its level\n"
	want := "map[A.a:pass A.b:fails A.c:fails, as in xterm A.d:skipped]"
	if got := fmt.Sprint(parseEsctest([]byte(log))); got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// A Screen that is asked for its cells answers as xterm does.
func TestScreenAnswers(t *testing.T) {
	var got []byte
	s := newScreen(10, 3, func(b []byte) { got = append(got, b...) })
	s.Write([]byte("\x1b[1;31mAB\x1b[m\x1b[7;1;1;1;1;2*y\x1b[1;1;1;2#|\x1b[1;1;1;3#|"))
	if want := "\x1bP7!~0083\x1b\\\x1b[0;1;31m\x1b[0m"; string(got) != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestComparePages(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pages")
	in := []vtPage{
		{Test: "1.1", Page: 1, Out: []byte("\x1b[1mab\x1b[m c"), Rows: rowsOf("ab c")},
		{Test: "1.1", Page: 2, Out: []byte("\r\nd"), Rows: rowsOf("ab c", "x")},
		{Test: "2", Page: 1, Out: []byte("ab c"), Rows: rowsOf("ab c")},
		{Test: "3", Page: 1, Out: []byte("d")},
	}
	in[0].Rows[0].SGR = map[int]string{0: "1", 1: "1", 2: "33", 70: "33"} // the colour of a blank does not count
	in[1].Rows[0].SGR = in[0].Rows[0].SGR
	in[2].Rows[0].SGR = map[int]string{0: "1"}
	if err := writePages(file, in); err != nil {
		t.Fatal(err)
	}
	pages, err := readPages(file)
	if err != nil {
		t.Fatal(err)
	}
	all, why := comparePages(pages)
	if got, want := fmt.Sprint(all), "map[1.1/1:pass 1.1/2:fails 2/1:fails 3/1:skipped]"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	for name, want := range map[string]string{"1.1/2": `row 2 is "d", want "x"`, "2/1": `row 1, column 1 ("ab c"): SGR "", want "1"`} {
		if why[name] != want {
			t.Errorf("%s: %s, want %s", name, why[name], want)
		}
	}
}

// rowsOf returns a page of 24 rows that begins with text.
func rowsOf(text ...string) []vtRow {
	rows := make([]vtRow, 24)
	for i, s := range text {
		rows[i].Text = s
	}
	return rows
}

// A recording as record_kitty.py makes them.
func TestPlayKitty(t *testing.T) {
	const cell = `[false,false,false,false,false,0,0,0,0]`
	line := func(text string) string {
		return `{"Text":["` + strings.Join(strings.Split(text, ""), `","`) + `"],"Style":[` + strings.TrimSuffix(strings.Repeat(cell+",", len(text)), ",") + `]}`
	}
	screen := func(test, row string) string {
		return `{"Test":"` + test + `","Cols":3,"Rows":1,"CellW":10,"CellH":20,"Events":[{"Out":"YWI=","X":2,"Y":0,"Lines":[` + line(row) + `],"Reply":""}]}`
	}
	file := filepath.Join(t.TempDir(), "kitty")
	if err := os.WriteFile(file, []byte(screen("s.same", "ab ")+"\n"+screen("s.other", "aX ")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	all, why, err := playKitty(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(all), "map[s.other/0:fails s.same/0:pass]"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	if got, want := why["s.other/0"], `row 0 is ["a" "b" " "], in kitty ["a" "X" " "]`; !strings.HasSuffix(got, want) {
		t.Errorf("%s, want %s", got, want)
	}
}
