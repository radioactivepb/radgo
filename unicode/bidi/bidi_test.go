package bidi

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

func openGz(t *testing.T, name string) *bufio.Scanner {
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(z)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	return sc
}

var classByName = func() map[string]Class {
	m := map[string]Class{}
	for i, n := range classNames {
		m[n] = Class(i)
	}
	return m
}()

// check compares levels (after L1) and visual order against expectations
// written as in the UCD test files ("x" for removed characters).
func check(initial []Class, p *paragraph, wantLevels []string, wantOrder []string) string {
	lv := lineLevels(initial, p.levels, p.level, 0, len(initial))
	for i, w := range wantLevels {
		if w == "x" {
			continue
		}
		if fmt.Sprint(lv[i]) != w {
			return fmt.Sprintf("levels %v, want %v", lv, wantLevels)
		}
	}
	var order []string
	for _, k := range reorder(lv) {
		if wantLevels[k] != "x" {
			order = append(order, strconv.Itoa(k))
		}
	}
	if strings.Join(order, " ") != strings.Join(wantOrder, " ") {
		return fmt.Sprintf("order %v, want %v (levels %v)", order, wantOrder, lv)
	}
	return ""
}

func TestBidiTest(t *testing.T) {
	sc := openGz(t, "BidiTest.txt.gz")
	var levels, order []string
	n, fails := 0, 0
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		switch {
		case line == "":
			continue
		case strings.HasPrefix(line, "@Levels:"):
			levels = strings.Fields(line[len("@Levels:"):])
			continue
		case strings.HasPrefix(line, "@Reorder:"):
			order = strings.Fields(line[len("@Reorder:"):])
			continue
		}
		in, bits, _ := strings.Cut(line, ";")
		var cls []Class
		for _, f := range strings.Fields(in) {
			cls = append(cls, classByName[f])
		}
		set, _ := strconv.Atoi(strings.TrimSpace(bits))
		for bit, dir := range []Direction{Auto, LeftToRight, RightToLeft} {
			if set&(1<<bit) == 0 {
				continue
			}
			n++
			p := newParagraph(cls, nil, dir)
			if msg := check(cls, p, levels, order); msg != "" {
				fails++
				if fails <= 20 {
					t.Errorf("%s dir=%d: %s", in, dir, msg)
				}
			}
		}
	}
	t.Logf("%d cases, %d failures", n, fails)
}

func TestBidiCharacterTest(t *testing.T) {
	sc := openGz(t, "BidiCharacterTest.txt.gz")
	n, fails := 0, 0
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, ";")
		var text strings.Builder
		for _, h := range strings.Fields(f[0]) {
			v, _ := strconv.ParseUint(h, 16, 32)
			text.WriteRune(rune(v))
		}
		dir := map[string]Direction{"0": LeftToRight, "1": RightToLeft, "2": Auto}[f[1]]
		wantPara := f[2]
		levels := strings.Fields(f[3])
		order := strings.Fields(f[4])
		n++
		res := Resolve(text.String(), dir)
		if len(res.paras) != 1 {
			// The test file holds single paragraphs only.
			t.Fatalf("%s: %d paragraphs", f[0], len(res.paras))
		}
		p := &paragraph{levels: res.levels, level: res.paras[0].Level}
		msg := ""
		if fmt.Sprint(p.level) != wantPara {
			msg = fmt.Sprintf("paragraph level %d, want %s", p.level, wantPara)
		} else {
			msg = check(res.initial, p, levels, order)
		}
		if msg != "" {
			fails++
			if fails <= 20 {
				t.Errorf("%s dir=%s: %s", f[0], f[1], msg)
			}
		}
	}
	t.Logf("%d cases, %d failures", n, fails)
}

func TestVisualRuns(t *testing.T) {
	s := "abc אבג (1-2) def"
	res := Resolve(s, LeftToRight)
	runs := res.VisualRuns(0, len(s))
	var got []string
	for _, r := range runs {
		got = append(got, fmt.Sprintf("%q@%d", s[r.Start:r.End], r.Level))
	}
	t.Log(got)
	if len(runs) < 3 || runs[0].Level != 0 || !runs[1].RTL() {
		t.Errorf("unexpected runs %v", got)
	}
	if m, ok := Mirror('('); !ok || m != ')' {
		t.Error("Mirror('(')")
	}
	if LookupClass(0x05D0) != R || LookupClass('1') != EN {
		t.Error("LookupClass")
	}
	if Resolve("hello", Auto).IsMixed() {
		t.Error("IsMixed on plain ASCII")
	}
}

func FuzzResolve(f *testing.F) {
	f.Add("abc אב (1) ‫x‬⁧y⁩\nz")
	f.Fuzz(func(t *testing.T, s string) {
		for _, d := range []Direction{Auto, LeftToRight, RightToLeft} {
			res := Resolve(s, d)
			for _, p := range res.Paragraphs() {
				total := 0
				for _, r := range res.VisualRuns(p.Start, p.End) {
					if r.Start >= r.End {
						t.Fatalf("empty run in %q", s)
					}
					total += r.End - r.Start
				}
				if total != p.End-p.Start {
					t.Fatalf("runs cover %d of %d bytes in %q", total, p.End-p.Start, s)
				}
			}
		}
	})
}

// TestLineRanges checks that lines outside the text, empty lines and
// reversed ranges give empty results instead of panicking.
func TestLineRanges(t *testing.T) {
	for _, s := range []string{"", "a", "a\nb", "א\n"} {
		r := Resolve(s, Auto)
		n := r.Len()
		for _, c := range [][2]int{{-1, 2}, {0, 0}, {n, n}, {n + 5, n + 9}, {2, 1}, {n, 0}, {0, n + 100}} {
			lv, order := r.LineLevels(c[0], c[1])
			if len(lv) != len(order) || len(lv) > n {
				t.Errorf("%q LineLevels%v = %v, %v", s, c, lv, order)
			}
			r.VisualRuns(c[0], c[1])
		}
	}
}
