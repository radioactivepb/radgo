package spell

import (
	"bytes"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// With SPELL_NOLIMIT set the work budgets are lifted, for an oracle built
// with Hunspell's TIMELIMIT values raised (suggestions otherwise differ
// where Hunspell's time limits cut a search short).
//
// TestRealDictionaries compares Check and Suggest with Hunspell on
// installed dictionaries, for dictionary words and random misspellings
// of them. SPELL_DICS lists dictionary paths without extension, comma
// separated (/usr/share/hunspell/en_US); SPELL_ORACLE is the oracle of
// TestHunspellSuite. SPELL_N sets the words per dictionary (default 400;
// a tenth also get suggestions, SPELL_SUG overrides).
func TestRealDictionaries(t *testing.T) {
	dics, oracle := os.Getenv("SPELL_DICS"), os.Getenv("SPELL_ORACLE")
	if dics == "" || oracle == "" {
		t.Skip("SPELL_DICS and SPELL_ORACLE not set")
	}
	if os.Getenv("SPELL_NOLIMIT") != "" {
		// Compare with an oracle built without Hunspell's time limits.
		sugCallBudget, suggestBudget, localBudget = math.MaxInt/8, math.MaxInt/2, math.MaxInt/16
	}
	n := 400
	if v, err := strconv.Atoi(os.Getenv("SPELL_N")); err == nil {
		n = v
	}
	nsug := n / 10
	if v, err := strconv.Atoi(os.Getenv("SPELL_SUG")); err == nil {
		nsug = v
	}
	for _, base := range strings.Split(dics, ",") {
		d, err := Open(base+".aff", base+".dic")
		if err != nil {
			t.Fatal(err)
		}
		dicData, _ := os.ReadFile(base + ".dic")
		var stems []string
		for _, l := range strings.Split(string(dicData), "\n")[1:] {
			if i := strings.IndexAny(l, "/\t "); i >= 0 {
				l = l[:i]
			}
			if l != "" {
				stems = append(stems, d.cs.decode(l))
			}
		}
		rng := rand.New(rand.NewPCG(1, uint64(len(stems))))
		var words []string
		for len(words) < n {
			w := []rune(stems[rng.IntN(len(stems))])
			switch k := rng.IntN(8); {
			case k == 0 || len(w) < 2:
			case k == 1:
				i := rng.IntN(len(w))
				w = slices.Delete(w, i, i+1)
			case k == 2:
				i := rng.IntN(len(w) - 1)
				w[i], w[i+1] = w[i+1], w[i]
			case k == 3:
				w[rng.IntN(len(w))] = w[rng.IntN(len(w))]
			case k == 4:
				i := rng.IntN(len(w) + 1)
				w = slices.Insert(w, i, w[rng.IntN(len(w))])
			case k == 5:
				for i := range w {
					w[i] = unicode.ToUpper(w[i])
				}
			case k == 6:
				w[0] = unicode.ToUpper(w[0])
				i := rng.IntN(len(w))
				w = slices.Delete(w, i, i+1)
			default:
				w2 := []rune(stems[rng.IntN(len(stems))])
				w = append(w, w2...)
			}
			s := string(w)
			if _, ok := d.cs.encode(s); ok && s != "" && !slices.Contains(words, s) {
				words = append(words, s)
			}
		}
		var enc []string
		for _, w := range words {
			e, _ := d.cs.encode(w)
			enc = append(enc, e)
		}
		run := func(ws []string, mode string) []string {
			cmd := exec.Command(oracle, base+".aff", base+".dic", mode)
			cmd.Stdin = strings.NewReader(strings.Join(ws, "\n") + "\n")
			var out bytes.Buffer
			cmd.Stdout = &out
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			return strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
		}
		checks := run(enc, "")
		badCheck, badSug := 0, 0
		for i, l := range checks {
			if got := d.Check(words[i]); got != (l == "1") {
				badCheck++
				t.Errorf("%s: Check(%q) = %v, Hunspell %v", base, words[i], got, !got)
			}
		}
		sugs := run(enc[:nsug], "s")
		for i, l := range sugs {
			_, s, _ := strings.Cut(l, "\t")
			var want []string
			if s != "" {
				for _, x := range strings.Split(s, "\x1f") {
					want = append(want, d.cs.decode(x))
				}
			}
			if got := d.Suggest(words[i]); !slices.Equal(got, want) {
				badSug++
				t.Errorf("%s: Suggest(%q) = %q, Hunspell %q", base, words[i], got, want)
			}
		}
		t.Logf("%s: %d checks (%d differ), %d suggestion lists (%d differ)", base, len(words), badCheck, nsug, badSug)
	}
}
