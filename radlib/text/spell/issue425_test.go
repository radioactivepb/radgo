package spell

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// issue425Dict is the dictionary of the report: r rules "AB", r rules
// "AA" and one "AAA", so that every "AA" rule looks at every follow-up
// rule for each letter of a word of a's.
func issue425Dict(t *testing.T, r, words int) *Dictionary {
	t.Helper()
	var aff strings.Builder
	aff.WriteString("SET UTF-8\n")
	fmt.Fprintf(&aff, "PHONE %d\n", 2*r+1)
	for range r {
		aff.WriteString("PHONE AB X\n")
	}
	for range r {
		aff.WriteString("PHONE AA Y\n")
	}
	aff.WriteString("PHONE AAA Z\n")
	var dic strings.Builder
	fmt.Fprintf(&dic, "%d\n", words)
	for i := range words {
		fmt.Fprintf(&dic, "%s%c%c\n", strings.Repeat("a", 30), 'b'+i%20, 'b'+i/20%20)
	}
	d, err := Load([]byte(aff.String()), []byte(dic.String()))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Issue #425: the work of phonetic codes (PHONE rules) was not bounded:
// quadratic in the rules per letter of every near dictionary entry, 11 s
// for a 44 KB .aff and a 10-word .dic. It is now charged to phoneBudget.
func TestIssue425PhoneWorkBounded(t *testing.T) {
	d := issue425Dict(t, 600, 10)
	word := strings.Repeat("a", 31) + "z"

	// One code of this table costs millions of steps.
	work := math.MaxInt
	if _, ok := phonet(strings.ToUpper(word), d.phone, &work); !ok || math.MaxInt-work < 600*600 {
		t.Fatalf("phonet: ok = %v, %d steps; want true and over %d", ok, math.MaxInt-work, 600*600)
	}
	// It stops when the work is gone, and reports it.
	work = 1000
	if code, ok := phonet(strings.ToUpper(word), d.phone, &work); ok || code != "" || work >= 0 || work < -100 {
		t.Errorf("phonet on 1000 steps: %q, ok = %v, %d left; want \"\", false, just below 0", code, ok, work)
	}

	// Suggest spends at most the budget on codes, however many entries
	// are near, and still answers from n-gram scores.
	defer func(old int) { phoneBudget = old }(phoneBudget)
	phoneBudget = 1 << 20
	c := &ctx{budget: suggestBudget}
	got := d.suggestTop(c, word, nil)
	if !c.phoneInit || c.phoneWork >= 0 || c.phoneWork < -100 {
		t.Errorf("after Suggest: phoneInit = %v, %d steps left of %d; want true and just below 0", c.phoneInit, c.phoneWork, phoneBudget)
	}
	if len(got) == 0 {
		t.Error("no suggestions once the phonetic budget was gone; want the n-gram ones")
	}
	// The same answer every time: the bound is work, not time.
	if again := d.Suggest(word); !slices.Equal(got, again) {
		t.Errorf("Suggest gave %v, then %v", got, again)
	}
}

// A table of ordinary size is nowhere near the budget, and its codes and
// suggestions are what they were.
func TestIssue425PhoneOrdinaryTable(t *testing.T) {
	aff := "SET UTF-8\nTRY esianrtolcdugmphbyfvkwz\nPHONE 9\n" +
		"PHONE AH(AEIOUY)-^ *H\nPHONE AR(AEIOUY)- *R\nPHONE A(HR)^ *\nPHONE A^ *\nPHONE AH(AEIOUY)- H\n" +
		"PHONE B B\nPHONE CK K\nPHONE PH F\nPHONE Z S\n"
	var dic strings.Builder
	words := []string{"phone", "fone", "back", "bak", "zebra", "sebra", "arab", "ahead", "phantom", "fantom"}
	fmt.Fprintf(&dic, "%d\n", len(words))
	for _, w := range words {
		dic.WriteString(w + "\n")
	}
	d, err := Load([]byte(aff), []byte(dic.String()))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range append(words, "fhantom", "zzebra", "bacck") {
		up := strings.ToUpper(w)
		want, _ := phonet(up, d.phone, nil)
		work := phoneBudget
		got, ok := phonet(up, d.phone, &work)
		if !ok || got != want {
			t.Errorf("phonet(%q) = %q, %v with a budget; %q without", up, got, ok, want)
		}
		if used := phoneBudget - work; used > 20*len(w) {
			t.Errorf("phonet(%q) took %d steps", up, used)
		}
	}
	if got := fmt.Sprint(phonetCodes(d, "PHONE", "BACK", "ZEBRA", "AHEAD", "ARAB")); got != "[F BK SB *H *RB]" {
		t.Errorf("codes = %s", got)
	}
	// Suggest with the default budget and with none gives the same.
	defer func(old int) { phoneBudget = old }(phoneBudget)
	for _, w := range []string{"fhantom", "zzebra", "bacck", "phne", "ahed"} {
		phoneBudget = 1 << 27
		a := d.Suggest(w)
		phoneBudget = math.MaxInt
		if b := d.Suggest(w); !slices.Equal(a, b) {
			t.Errorf("Suggest(%q) = %v with the default budget, %v with none", w, a, b)
		}
	}
}

func phonetCodes(d *Dictionary, words ...string) []string {
	var out []string
	for _, w := range words {
		c, _ := phonet(w, d.phone, nil)
		out = append(out, c)
	}
	return out
}
