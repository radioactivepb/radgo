package xkb

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestRuneParenthesised checks the keysyms whose U+ code keysymdef.h writes
// in parentheses. libxkbcommon's xkb_keysym_to_utf32 maps all of them, and
// an earlier generator dropped them, so typing these keys gave no text.
func TestRuneParenthesised(t *testing.T) {
	want := map[uint32]rune{
		0x08a2: '┌', 0x08a3: '─', 0x08a6: '│',
		0x0aac: '␣', 0x0abc: '⟨', 0x0abd: '.', 0x0abe: '⟩',
		0x0aca: '☓', 0x0acc: '◁', 0x0acd: '▷', 0x0ace: '○', 0x0acf: '▯',
		0x0adb: '▬', 0x0adc: '◀', 0x0add: '▶', 0x0ade: '●', 0x0adf: '▮',
		0x0ae0: '◦', 0x0ae1: '▫', 0x0ae2: '▭', 0x0ae3: '△', 0x0ae4: '▽',
		0x0ae5: '☆', 0x0ae6: '•', 0x0ae7: '▪', 0x0ae8: '▲', 0x0ae9: '▼',
		0x0aea: '☜', 0x0aeb: '☞',
		0x0ba3: '<', 0x0ba6: '>', 0x0ba8: '∨', 0x0ba9: '∧',
		0x0bc0: '¯', 0x0bc3: '∩', 0x0bc6: '_', 0x0bd6: '∪', 0x0bd8: '⊃', 0x0bda: '⊂',
		0x0eff: '₩',
	}
	if len(want) != 40 {
		t.Fatalf("table has %d entries, want 40", len(want))
	}
	for sym, r := range want {
		if got := Rune(sym); got != r {
			t.Errorf("Rune(%#x) = %q, want %q", sym, got, r)
		}
	}
}

// TestRuneRadTermSubset checks that every mapping in RadTerm's table, which
// this package's table replaced, is still here. leftanglebracket and
// rightanglebracket differ on purpose: RadTerm used keysymdef.h's deprecated
// U+2329 and U+232A, this package follows libxkbcommon (U+27E8, U+27E9).
func TestRuneRadTermSubset(t *testing.T) {
	differ := map[uint32]rune{0x0abc: 0x27e8, 0x0abe: 0x27e9}
	f, err := os.Open("testdata/radterm-keysymrune.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("bad line %q", line)
		}
		sym, err1 := strconv.ParseUint(fields[0], 0, 32)
		r, err2 := strconv.ParseUint(fields[1], 0, 32)
		if err1 != nil || err2 != nil {
			t.Fatalf("bad line %q", line)
		}
		want := rune(r)
		if d, ok := differ[uint32(sym)]; ok {
			want = d
		}
		if got := Rune(uint32(sym)); got != want {
			t.Errorf("Rune(%#x) = %q, want %q", sym, got, want)
		}
		n++
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n != 762 {
		t.Errorf("read %d mappings, want 762", n)
	}
}
