package spell

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Issue #526: addAffix put every rule at the front of its lists with a
// fresh copy of the list, so Open was quadratic in the number of rules of
// one flag (80,000 rules, a 1.3 MB .aff file: 33 s). The test measures
// memory, which the copies dominated, rather than time.
func TestIssue526AffixLoadLinear(t *testing.T) {
	open := func(n int) (*Dictionary, uint64) {
		dir := t.TempDir()
		var sb strings.Builder
		sb.WriteString("SET UTF-8\n")
		fmt.Fprintf(&sb, "PFX A Y %d\n", n)
		for i := 0; i < n; i++ {
			fmt.Fprintf(&sb, "PFX A 0 p%d .\n", i)
		}
		fmt.Fprintf(&sb, "SFX B Y %d\n", n)
		for i := 0; i < n; i++ {
			// The same appendix for all, and an empty one for every other.
			fmt.Fprintf(&sb, "SFX B x%d %s .\n", i, []string{"s", "0"}[i%2])
		}
		aff, dic := filepath.Join(dir, "x.aff"), filepath.Join(dir, "x.dic")
		if err := os.WriteFile(aff, []byte(sb.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dic, []byte("3\nword/AB\nwox2/B\nwex3/B\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		d, err := Open(aff, dic)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatal(err)
		}
		return d, after.TotalAlloc - before.TotalAlloc
	}
	_, small := open(2000)
	d, large := open(16000)
	// Eight times the rules: about 8 times the memory when linear, 64
	// times when every rule copies its list.
	if large > 16*small {
		t.Errorf("Open allocated %d bytes for 2000 rules a flag and %d for 16000 (x%d): not linear",
			small, large, large/small)
	}

	// The lists are still latest first, as Hunspell's are.
	fa, fb := d.decodeFlag("A"), d.decodeFlag("B")
	pfx, sfx := d.pfxByFlag[fa], d.sfxByFlag[fb]
	if len(pfx) != 16000 || pfx[0].appnd != "p15999" || pfx[len(pfx)-1].appnd != "p0" {
		t.Errorf("prefixes of flag A: %d, not latest first", len(pfx))
	}
	if len(sfx) != 16000 || sfx[0].strip != "x15999" || sfx[len(sfx)-1].strip != "x0" {
		t.Errorf("suffixes of flag B: %d, not latest first", len(sfx))
	}
	if l := d.sfxByKey["s"]; len(l) != 8000 || l[0].strip != "x15998" || l[len(l)-1].strip != "x0" {
		t.Errorf("suffixes with appendix s: %d, not latest first", len(l))
	}
	if l := d.sfxEmpty; len(l) != 8000 || l[0].strip != "x15999" || l[len(l)-1].strip != "x1" {
		t.Errorf("suffixes with an empty appendix: %d, not latest first", len(l))
	}
	if l := d.pfxByKey["p7"]; len(l) != 1 || l[0].appnd != "p7" {
		t.Errorf("prefixes with appendix p7: %d", len(l))
	}
	if !d.Check("p7word") || !d.Check("wos") || !d.Check("we") || d.Check("q7word") {
		t.Error("affixed forms: want p7word, wos and we accepted, q7word refused")
	}
}
