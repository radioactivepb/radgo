package xkb

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestGoldenLibxkbcommon compares every key under ten modifier
// combinations and two groups with what libxkbcommon 1.6 produces for the
// same keymaps (testdata/golden/gen_golden.py). Caps Lock is applied the
// way clients should: ToUpper when Lock is on and not consumed.
func TestGoldenLibxkbcommon(t *testing.T) {
	combos := map[string]uint32{
		"none": 0, "Shift": ModShift, "Lock": ModLock, "Shift+Lock": ModShift | ModLock,
		"Mod5": ModMod5, "Shift+Mod5": ModShift | ModMod5, "Control": ModControl,
		"Mod2": ModMod2, "Shift+Mod2": ModShift | ModMod2, "Control+Mod1": ModControl | ModMod1,
	}
	for _, name := range []string{"us", "de", "us_ru", "fr", "us_de"} {
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile("testdata/golden/" + name + ".xkb")
			if err != nil {
				t.Fatal(err)
			}
			km, err := Parse(string(src))
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Open("testdata/golden/" + name + ".golden")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			type want struct {
				sym  uint32
				text string
			}
			expect := map[string]want{}
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				line := sc.Text()
				fs := strings.Fields(line)
				if fs[0] == "repeat" {
					continue
				}
				sym, _ := strconv.ParseUint(fs[3], 0, 32)
				_, quoted, _ := strings.Cut(strings.SplitN(line, " ", 4)[3], " ")
				text, err := strconv.Unquote(quoted)
				if err != nil {
					t.Fatalf("bad golden line %q", line)
				}
				expect[fs[0]+" "+fs[1]+" "+fs[2]] = want{uint32(sym), text}
			}
			fails := 0
			for cname, mods := range combos {
				for group := uint32(0); group < 2; group++ {
					for kc := uint32(8); kc < 256; kc++ {
						w := expect[fmt.Sprintf("%s %d %d", cname, group, kc)]
						if w.sym == 0x39c {
							// libxkbcommon 1.6 upper-cases MICRO SIGN to the raw
							// value 0x39c, not a valid keysym; we give Greek_MU.
							w = want{0x7cc, "Μ"}
						}
						sym, consumed := km.Lookup(kc-8, group, mods)
						if mods&ModLock != 0 && consumed&ModLock == 0 {
							sym = ToUpper(sym)
						}
						ok := sym == w.sym
						// Text: compare printable output only; control
						// characters from Ctrl are the client's business.
						if r := Rune(sym); ok && mods&ModControl == 0 && r >= 0x20 && r != 0x7f && w.text != string(r) {
							ok = false
						} else if ok && mods&ModControl == 0 && r == 0 && w.text >= " " && w.text != "\x7f" {
							ok = false // typed nothing (#276)
						}
						if !ok {
							fails++
							if fails <= 20 {
								t.Errorf("%s group %d key %d: got %#x (%q), want %#x (%q)", cname, group, kc, sym, Rune(sym), w.sym, w.text)
							}
						}
					}
				}
			}
			if fails > 20 {
				t.Errorf("%d mismatches in total", fails)
			}
		})
	}
}
