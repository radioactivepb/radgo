package fuzzy

import (
	"bufio"
	"compress/gzip"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// The reference data in testdata/fzf comes from fzf v0.65.0 through
// testdata/fzfgen (see the comment there for how to regenerate it).
// Pairs where our folding differs from fzf's (the known differences in
// DESIGN.md: wider diacritic folding, case folding of title-case and
// sigma, backslash as a SchemePath delimiter) are skipped and counted.

func readLinesT(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func readGz(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	sc := bufio.NewScanner(zr)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if line := sc.Text(); !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

type fzfTerm struct {
	score, start, end int
	pos               []int
}

type fzfData struct {
	corpus []string
	pats   []string
	modes  [][2]bool          // fzf's case-sensitive and normalize per pattern
	fold   map[[3]int]string  // cs, norm, candidate → fzf's folded candidate
	terms  map[string]fzfTerm // "scheme algo pattern candidate"
}

func loadFzf(t *testing.T) *fzfData {
	d := &fzfData{
		corpus: readLinesT(t, "testdata/fzf/corpus.txt"),
		fold:   map[[3]int]string{},
		terms:  map[string]fzfTerm{},
	}
	b2i := func(s string) int {
		if s == "true" {
			return 1
		}
		return 0
	}
	for _, line := range readGz(t, "testdata/fzf/terms.txt.gz") {
		f := strings.SplitN(line, " ", 5)
		switch f[0] {
		case "P":
			s, err := strconv.Unquote(f[4])
			if err != nil {
				t.Fatal(err)
			}
			d.pats = append(d.pats, s)
			d.modes = append(d.modes, [2]bool{f[2] == "true", f[3] == "true"})
		case "F":
			ci, _ := strconv.Atoi(f[3])
			s, err := strconv.Unquote(f[4])
			if err != nil {
				t.Fatal(err)
			}
			d.fold[[3]int{b2i(f[1]), b2i(f[2]), ci}] = s
		case "M":
			g := strings.Fields(line)
			var r fzfTerm
			r.score, _ = strconv.Atoi(g[5])
			r.start, _ = strconv.Atoi(g[6])
			r.end, _ = strconv.Atoi(g[7])
			if g[8] != "-" {
				for _, p := range strings.Split(g[8], ",") {
					v, _ := strconv.Atoi(p)
					r.pos = append(r.pos, v)
				}
			}
			d.terms[strings.Join(g[1:5], " ")] = r
		}
	}
	return d
}

// comparable reports whether candidate ci folds the same way in fzf and
// here under the pattern's mode and scheme, and returns our folded text.
func (d *fzfData) comparable(ci int, p *Pattern, cs, nm bool) (*text, bool) {
	c := d.corpus[ci]
	if p.opt.Scheme == SchemePath && strings.ContainsRune(c, '\\') {
		return nil, false
	}
	want, ok := d.fold[[3]int{b2iBool(cs), b2iBool(nm), ci}]
	if !ok {
		return nil, false
	}
	t := &text{}
	var f folder
	f.build(t, c, p.term.mode, p.sc, p.opt.MaxCandidateBytes)
	if len(t.r) != t.srcRunes || string(t.r) != want {
		return nil, false
	}
	for _, r := range c {
		if unicode.IsTitle(r) || unicode.IsMark(r) {
			return nil, false
		}
	}
	return t, true
}

func b2iBool(b bool) int {
	if b {
		return 1
	}
	return 0
}

// patternComparable reports whether our compiled pattern resolves like
// fzf's.
func (d *fzfData) patternComparable(p *Pattern, pi int) (cs, nm, ok bool) {
	src := d.pats[pi]
	cs, nm = d.modes[pi][0], d.modes[pi][1]
	if p.empty || p.term.mode.ignoreCase == cs || p.term.mode.fold != nm {
		return cs, nm, false
	}
	want := []rune(src)
	if !cs {
		want = []rune(strings.ToLower(src))
	}
	return cs, nm, slices.Equal(p.term.runes, want)
}

func TestConformanceTerms(t *testing.T) {
	d := loadFzf(t)
	compared, skipped := 0, 0
	var s scratch
	var kmp []int32
	for si, sname := range []string{"default", "path", "history"} {
		for pi, src := range d.pats {
			p, err := Compile(src, &Options{Scheme: Scheme(si)})
			if err != nil {
				t.Fatal(err)
			}
			cs, nm, ok := d.patternComparable(p, pi)
			if !ok {
				skipped += len(d.corpus)
				continue
			}
			for ci := range d.corpus {
				tx, ok := d.comparable(ci, p, cs, nm)
				if !ok {
					skipped++
					continue
				}
				compared++
				key := func(algo string) string {
					return strconv.Itoa(si) + " " + algo + " " + strconv.Itoa(pi) + " " + strconv.Itoa(ci)
				}
				// v2 (fzf's start with positions comes from the
				// backtrace; we compare score, end and positions).
				var pos []int
				r, ok := matchV2(tx, p.sc, p.term.runes, &s, &pos, true)
				w, wok := d.terms[key("v2")]
				if ok != wok {
					t.Errorf("%s v2 %q in %q: match %v, fzf %v", sname, src, d.corpus[ci], ok, wok)
				} else if ok && (r.score != w.score || r.end != w.end || !slices.Equal(pos, w.pos)) {
					t.Errorf("%s v2 %q in %q: score %d end %d pos %v, fzf %d %d %v", sname, src, d.corpus[ci], r.score, r.end, pos, w.score, w.end, w.pos)
				}
				pos = pos[:0]
				r, ok = matchGreedy(tx, p.sc, p.term.runes, &pos, true)
				w, wok = d.terms[key("v1")]
				if ok != wok {
					t.Errorf("%s v1 %q in %q: match %v, fzf %v", sname, src, d.corpus[ci], ok, wok)
				} else if ok && (r.score != w.score || r.start != w.start || r.end != w.end || !slices.Equal(pos, w.pos)) {
					t.Errorf("%s v1 %q in %q: %d [%d,%d) %v, fzf %d [%d,%d) %v", sname, src, d.corpus[ci], r.score, r.start, r.end, pos, w.score, w.start, w.end, w.pos)
				}
				r, ok = matchExact(tx, p.sc, p.term.runes, &kmp, nil, true)
				w, wok = d.terms[key("exact")]
				if ok != wok {
					t.Errorf("%s exact %q in %q: match %v, fzf %v", sname, src, d.corpus[ci], ok, wok)
				} else if ok && (r.score != w.score || r.start != w.start || r.end != w.end) {
					t.Errorf("%s exact %q in %q: %d [%d,%d), fzf %d [%d,%d)", sname, src, d.corpus[ci], r.score, r.start, r.end, w.score, w.start, w.end)
				}
			}
		}
	}
	t.Logf("compared %d pattern/candidate pairs per algorithm, skipped %d", compared, skipped)
	if compared < 100000 || skipped*10 > compared {
		t.Errorf("too few comparable pairs: %d compared, %d skipped", compared, skipped)
	}
}

// knownRankDiffs lists rankings where fzf's own output depends on
// memory left over from earlier matches: FuzzyMatchV2's backtrace reads
// run lengths of table cells it never wrote, which in the fzf binary
// hold values from the previous candidate (its slab is reused). With
// fresh memory fzf agrees with us. Example: for "og" in
// "src/foo_bar.go" under --scheme=path, algo.FuzzyMatchV2 with a used
// slab starts the alignment at 6, with fresh memory at 5, which moves
// the candidate in the pathname tie-break.
var knownRankDiffs = map[string]string{
	"path - og": "stale slab memory in fzf's backtrace",
}

func TestConformanceRank(t *testing.T) {
	d := loadFzf(t)
	tbNames := map[string]Tiebreak{"length": ByLength, "begin": ByBegin, "end": ByEnd, "chunk": ByChunk, "pathname": ByPathname, "index": ByIndex}
	schemesByName := map[string]Scheme{"default": SchemeDefault, "path": SchemePath, "history": SchemeHistory}
	compared, skipped := 0, 0
	for _, line := range readGz(t, "testdata/fzf/rank.txt.gz") {
		f := strings.Split(line, " ")
		sch := schemesByName[f[1]]
		var tb []Tiebreak
		if f[2] != "-" {
			for _, n := range strings.Split(f[2], ",") {
				tb = append(tb, tbNames[n])
			}
		}
		pi, _ := strconv.Atoi(f[3])
		var want []int
		if len(f) > 4 && f[4] != "" {
			for _, s := range strings.Split(f[4], ",") {
				v, _ := strconv.Atoi(s)
				want = append(want, v)
			}
		}
		src := d.pats[pi]
		p, err := Compile(src, &Options{Scheme: sch})
		if err != nil {
			t.Fatal(err)
		}
		cs, nm, ok := d.patternComparable(p, pi)
		if !ok {
			skipped++
			continue
		}
		// Rank only the candidates that fold alike in both.
		var idx []int
		keep := map[int]bool{}
		for ci := range d.corpus {
			if _, ok := d.comparable(ci, p, cs, nm); ok {
				idx = append(idx, ci)
				keep[ci] = true
			}
		}
		hits, err := p.NewMatcher().RankFunc(len(idx), func(i int) string { return d.corpus[idx[i]] }, &RankOptions{Tiebreak: tb})
		if err != nil {
			t.Fatal(err)
		}
		var got []int
		for _, h := range hits {
			got = append(got, idx[h.Index])
		}
		var w []int
		for _, ci := range want {
			if keep[ci] {
				w = append(w, ci)
			}
		}
		compared++
		if why, ok := knownRankDiffs[f[1]+" "+f[2]+" "+src]; ok {
			if slices.Equal(got, w) {
				t.Errorf("%s %s %q: listed as a known difference (%s) but now agrees with fzf", f[1], f[2], src, why)
			}
			continue
		}
		if !slices.Equal(got, w) {
			t.Errorf("%s %s %q:\n got %v\nwant %v", f[1], f[2], src, got, w)
		}
	}
	t.Logf("compared %d rankings, skipped %d", compared, skipped)
	if compared < 2000 {
		t.Errorf("too few rankings compared: %d", compared)
	}
}
