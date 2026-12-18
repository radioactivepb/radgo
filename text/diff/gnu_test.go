package diff

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The tests in this file compare with the real tools (GNU diffutils,
// git, GNU patch) as black boxes. They run only when DIFF_TOOLS=1 and the
// tools are installed, so the default go test stays hermetic; the
// committed golden set (testdata/golden.txtar) holds their answers for the
// default run. Regenerate it with DIFF_TOOLS=1 go test -run TestDiffGolden -update.

func diffToolsWanted(t *testing.T, tools ...string) {
	t.Helper()
	if os.Getenv("DIFF_TOOLS") != "1" {
		t.Skip("set DIFF_TOOLS=1 to compare with the installed diff, git and patch")
	}
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
}

// diffRandomText makes a text of n lines over an alphabet of k symbols.
func diffRandomText(r *rand.Rand, n, k int) []byte {
	var b bytes.Buffer
	for range n {
		fmt.Fprintf(&b, "%c\n", 'a'+r.IntN(k))
	}
	return b.Bytes()
}

// diffMutate changes a text: inserts, deletes and replaces lines.
func diffMutate(r *rand.Rand, a []byte, k int) []byte {
	lines := SplitLines(string(a))
	for range 1 + r.IntN(4) {
		i := 0
		if len(lines) > 0 {
			i = r.IntN(len(lines) + 1)
		}
		switch r.IntN(3) {
		case 0:
			lines = append(lines[:i], append([]string{fmt.Sprintf("%c\n", 'a'+r.IntN(k+1))}, lines[i:]...)...)
		case 1:
			if i < len(lines) {
				lines = append(lines[:i], lines[i+1:]...)
			}
		case 2:
			if i < len(lines) {
				lines[i] = fmt.Sprintf("%c\n", 'a'+r.IntN(k+1))
			}
		}
	}
	return []byte(strings.Join(lines, ""))
}

func runTool(t *testing.T, dir string, name string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC", "GIT_CONFIG_NOSYSTEM=1", "HOME="+dir)
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() > 1 {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
	}
	return out
}

// diffCase makes the i-th random input pair: small alphabets to force
// ties, with final-newline and CRLF variants.
func diffCase(r *rand.Rand, i int) (a, b []byte) {
	k := 2 + r.IntN(4)
	a = diffRandomText(r, r.IntN(30), k)
	b = diffMutate(r, a, k)
	if i%3 == 0 {
		b = diffRandomText(r, r.IntN(30), k)
	}
	if i%7 == 1 && len(a) > 0 {
		a = a[:len(a)-1]
	}
	if i%11 == 2 && len(b) > 0 {
		b = b[:len(b)-1]
	}
	if i%13 == 3 {
		a = bytes.ReplaceAll(a, []byte("\n"), []byte("\r\n"))
		b = bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n"))
	}
	return a, b
}

// diffToolCase is one comparison with a tool: the Go result and the
// tool's, for the golden set.
type diffToolCase struct {
	name     string
	a, b     []byte
	got      string
	want     string
	sameDist bool
}

func diffToolCases(t *testing.T, n int) []diffToolCase {
	dir := t.TempDir()
	r := rand.New(rand.NewPCG(1, 2))
	var cases []diffToolCase
	for i := range n {
		a, b := diffCase(r, i)
		os.WriteFile(filepath.Join(dir, "a"), a, 0o644)
		os.WriteFile(filepath.Join(dir, "b"), b, 0o644)
		var tool []byte
		var opt *UnifiedOptions
		name := fmt.Sprintf("diff-%d", i)
		if i%2 == 1 {
			name = fmt.Sprintf("git-%d", i)
			tool = runTool(t, dir, "git", "diff", "--no-index", "--no-color", "--minimal",
				"--no-indent-heuristic", "--no-ext-diff", "a", "b")
			opt = &UnifiedOptions{Git: true}
		} else {
			tool = runTool(t, dir, "diff", "-u", "--minimal", "--label", "a", "--label", "b", "a", "b")
		}
		an, bn := "a", "b"
		if opt != nil {
			an, bn = "a/a", "b/b"
		}
		fp, err := Unified(an, bn, a, b, opt)
		if err != nil {
			t.Fatal(err)
		}
		c := diffToolCase{name: name, a: a, b: b, got: fp.String(), want: string(tool)}
		wp, err := Parse(tool, nil)
		if err != nil {
			t.Fatalf("%s: Parse of the tool's output: %v\n%s", name, err, tool)
		}
		c.sameDist = len(wp.Files) == 0 && len(fp.Hunks) == 0 ||
			len(wp.Files) == 1 && patchDist(fp) == patchDist(wp.Files[0])
		cases = append(cases, c)
	}
	return cases
}

func TestDiffToolsUnified(t *testing.T) {
	diffToolsWanted(t, "diff", "git")
	same := 0
	cases := diffToolCases(t, 2000)
	for _, c := range cases {
		if !c.sameDist {
			t.Fatalf("%s: not minimal\na=%q\nb=%q\ngot:\n%s\nwant:\n%s", c.name, c.a, c.b, c.got, c.want)
		}
		if c.got == c.want {
			same++
		} else if os.Getenv("DIFF_SHOW") != "" {
			t.Logf("%s differs\na=%q\nb=%q\ngot:\n%s\nwant:\n%s", c.name, c.a, c.b, c.got, c.want)
		}
	}
	t.Logf("%d of %d byte-identical with diff -u --minimal / git diff --minimal", same, len(cases))
}

func patchDist(f *FilePatch) int {
	n := 0
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			if l.Op != Equal {
				n++
			}
		}
	}
	return n
}

// diffWords makes a text of n lines, each one of k words, so that lines
// repeat sometimes but not often.
func diffWords(r *rand.Rand, n, k int) []byte {
	var b bytes.Buffer
	for range n {
		fmt.Fprintf(&b, "w%d\n", r.IntN(k))
	}
	return b.Bytes()
}

// diffShift changes text the way it changes between making and applying
// a patch: lines added or removed above, context lines edited.
func diffShift(r *rand.Rand, t []byte) []byte {
	lines := SplitLines(string(t))
	for range r.IntN(4) {
		i := r.IntN(len(lines) + 1)
		switch r.IntN(3) {
		case 0:
			lines = append(lines[:i], append([]string{fmt.Sprintf("new%d\n", r.IntN(5))}, lines[i:]...)...)
		case 1:
			if i < len(lines) {
				lines = append(lines[:i], lines[i+1:]...)
			}
		case 2:
			if i < len(lines) {
				lines[i] = fmt.Sprintf("edit%d\n", r.IntN(5))
			}
		}
	}
	return []byte(strings.Join(lines, ""))
}

// patchReport is what GNU patch printed about each hunk.
type patchReport struct {
	applied  bool
	line     int
	offset   int
	fuzz     int
	reversed bool
}

func parsePatchVerbose(out string, n int) []patchReport {
	rep := make([]patchReport, n)
	reversed := strings.Contains(out, "eversed (or previously applied) patch detected") || strings.Contains(out, "Unreversed patch detected")
	for _, l := range strings.Split(out, "\n") {
		var h, at int
		if _, err := fmt.Sscanf(l, "Hunk #%d succeeded at %d", &h, &at); err == nil && h >= 1 && h <= n {
			r := patchReport{applied: true, line: at}
			if i := strings.Index(l, "with fuzz "); i >= 0 {
				fmt.Sscanf(l[i:], "with fuzz %d", &r.fuzz)
			}
			if i := strings.Index(l, "(offset "); i >= 0 {
				fmt.Sscanf(l[i:], "(offset %d", &r.offset)
			}
			rep[h-1] = r
		}
	}
	if reversed {
		for i := range rep {
			rep[i].reversed = true
		}
	}
	return rep
}

func TestDiffToolsPatch(t *testing.T) {
	diffToolsWanted(t, "patch")
	diffPatchCompare(t, diffN(1500), nil)
}

// diffPatchGolden records n patch runs for the golden set.
func diffPatchGolden(t *testing.T, n int) []diffGolden {
	var g []diffGolden
	diffPatchCompare(t, n, &g)
	return g
}

// diffPatchCompare applies random patches with GNU patch and Apply and
// compares the results; with rec, it also records them.
func diffPatchCompare(t *testing.T, n int, rec *[]diffGolden) {
	dir := t.TempDir()
	r := rand.New(rand.NewPCG(3, uint64(diffN(4))))
	for i := range n {
		a := diffWords(r, 5+r.IntN(40), 10+r.IntN(40))
		b := diffShift(r, a)
		if bytes.Equal(a, b) {
			continue
		}
		ctx := 1 + r.IntN(3)
		fp, err := Unified("x", "x", a, b, &UnifiedOptions{Context: ctx})
		if err != nil {
			t.Fatal(err)
		}
		text := diffShift(r, a)
		if i%17 == 0 {
			text = b // already applied
		}
		fuzz := r.IntN(4)
		reverse := i%5 == 4
		pf := fp
		args := []string{"-N", "--verbose", "-F", fmt.Sprint(fuzz),
			"-o", "out", "-r", "rej", "--reject-format=unified", "-i", "p", "t"}
		if reverse {
			pf = fp.Reverse()
			args = append([]string{"-R"}, args...)
		}
		os.WriteFile(filepath.Join(dir, "p"), []byte(pf.String()), 0o644)
		os.WriteFile(filepath.Join(dir, "t"), text, 0o644)
		os.Remove(filepath.Join(dir, "out"))
		os.Remove(filepath.Join(dir, "rej"))
		out := runTool(t, dir, "patch", args...)
		wantText, _ := os.ReadFile(filepath.Join(dir, "out"))
		wantRej, _ := os.ReadFile(filepath.Join(dir, "rej"))
		want := parsePatchVerbose(string(out), len(fp.Hunks))

		res, err := Apply(text, pf, &ApplyOptions{Fuzz: fuzz, NoFuzz: fuzz == 0, Reverse: reverse})
		if err != nil && res == nil {
			t.Fatalf("case %d: %v", i, err)
		}
		var got []patchReport
		for _, h := range res.Hunks {
			got = append(got, patchReport{h.Applied, h.Line, h.Offset, h.Fuzz, h.Reversed})
		}
		ctxMsg := fmt.Sprintf("case %d (fuzz %d)\npatch:\n%s\ntext=%q\npatch said:\n%s", i, fuzz, fp, text, out)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s\ngot  %+v\nwant %+v", ctxMsg, got, want)
			continue
		}
		if !want[0].reversed && string(res.Text) != string(wantText) {
			t.Errorf("%s\ntext got %q\nwant %q", ctxMsg, res.Text, wantText)
			continue
		}
		var gotRej string
		if reverse {
			continue // patch -R writes rejects reversed; not compared
		}
		if rf := res.Rejects(fp); rf != nil {
			rf.OldStamp, rf.NewStamp = "", ""
			gotRej = rf.String()
		}
		// patch writes the .rej headers with the file names and no stamps.
		if gotRej != string(wantRej) {
			t.Errorf("%s\nrej got:\n%s\nwant:\n%s", ctxMsg, gotRej, wantRej)
		}
	}
}

// diffN returns n, or DIFF_N when set, for longer tool runs.
func diffN(n int) int {
	var v int
	if _, err := fmt.Sscan(os.Getenv("DIFF_N"), &v); err == nil && v > 0 {
		return v
	}
	return n
}

var diffUpdate = flag.Bool("update", false, "rewrite testdata/golden.json from the installed tools (needs DIFF_TOOLS=1)")

// diffGolden is one recorded answer of a tool.
type diffGolden struct {
	Kind string `json:"kind"` // "diff", "git" or "patch"
	A    string `json:"a,omitempty"`
	B    string `json:"b,omitempty"`
	// Tool output: the unified diff, or for patch the patched text.
	Want string `json:"want"`
	// Identical is set when our output was byte-identical when recorded;
	// otherwise only the edit distance is compared.
	Identical bool `json:"identical,omitempty"`

	// For "patch": the patch, the text, the options and what patch did.
	Patch   string       `json:"patch,omitempty"`
	Text    string       `json:"text,omitempty"`
	Fuzz    int          `json:"fuzz,omitempty"`
	Reverse bool         `json:"reverse,omitempty"`
	Hunks   []HunkResult `json:"hunks,omitempty"`
	Rej     string       `json:"rej,omitempty"`
}

func TestDiffGolden(t *testing.T) {
	path := filepath.Join("testdata", "golden.json")
	if *diffUpdate {
		diffToolsWanted(t, "diff", "git", "patch")
		var g []diffGolden
		for _, c := range diffToolCases(t, 300) {
			kind := "diff"
			if strings.HasPrefix(c.name, "git") {
				kind = "git"
			}
			if !c.sameDist {
				t.Fatalf("%s: not minimal", c.name)
			}
			g = append(g, diffGolden{Kind: kind, A: string(c.a), B: string(c.b), Want: c.want, Identical: c.got == c.want})
		}
		g = append(g, diffPatchGolden(t, 300)...)
		data, err := json.MarshalIndent(g, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var g []diffGolden
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatal(err)
	}
	identical, total := 0, 0
	for i, c := range g {
		switch c.Kind {
		case "diff", "git":
			var opt *UnifiedOptions
			an, bn := "a", "b"
			if c.Kind == "git" {
				opt = &UnifiedOptions{Git: true}
				an, bn = "a/a", "b/b"
			}
			fp, err := Unified(an, bn, []byte(c.A), []byte(c.B), opt)
			if err != nil {
				t.Fatal(err)
			}
			got := fp.String()
			total++
			if got == c.Want {
				identical++
			} else if c.Identical {
				t.Errorf("record %d: output changed\na=%q\nb=%q\ngot:\n%s\nwant:\n%s", i, c.A, c.B, got, c.Want)
			}
			wp, err := Parse([]byte(c.Want), nil)
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			if len(wp.Files) > 0 {
				want = patchDist(wp.Files[0])
			}
			if d := patchDist(fp); d != want {
				t.Errorf("record %d: distance %d, tool %d", i, d, want)
			}
		case "patch":
			p, err := Parse([]byte(c.Patch), nil)
			if err != nil || len(p.Files) != 1 {
				t.Fatalf("record %d: %v", i, err)
			}
			res, err := Apply([]byte(c.Text), p.Files[0], &ApplyOptions{Fuzz: c.Fuzz, NoFuzz: c.Fuzz == 0, Reverse: c.Reverse})
			if res == nil {
				t.Fatalf("record %d: %v", i, err)
			}
			if fmt.Sprint(res.Hunks) != fmt.Sprint(c.Hunks) {
				t.Errorf("record %d: hunks %+v, patch %+v", i, res.Hunks, c.Hunks)
			}
			if (len(c.Hunks) == 0 || !c.Hunks[0].Reversed) && string(res.Text) != c.Want {
				t.Errorf("record %d: text %q, patch %q", i, res.Text, c.Want)
			}
			if !c.Reverse {
				rej := ""
				if rf := res.Rejects(p.Files[0]); rf != nil {
					rej = rf.String()
				}
				if rej != c.Rej {
					t.Errorf("record %d: rejects\n%s\npatch wrote\n%s", i, rej, c.Rej)
				}
			}
		}
	}
	t.Logf("%d of %d diffs byte-identical with the tools", identical, total)
}
