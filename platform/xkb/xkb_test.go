package xkb

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

func load(t *testing.T, name string) *Keymap {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	km, err := Parse(string(b))
	if err != nil {
		t.Fatal(err)
	}
	return km
}

// TestGolden compares every key under several modifier combinations and
// both groups with libxkbcommon's answers (see testdata/gen_golden.py).
func TestGolden(t *testing.T) {
	for _, name := range []string{"us", "de", "us_ru", "fr"} {
		t.Run(name, func(t *testing.T) {
			km := load(t, name+".xkb")
			f, err := os.Open("testdata/" + name + ".golden")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()

			// Golden lines list only keys that produce something, so
			// collect them and also check that every other key is silent.
			type want struct {
				sym  Keysym
				text string
			}
			expect := map[string]want{}
			repeats := map[uint32]bool{}
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				fs := strings.Fields(sc.Text())
				if fs[0] == "repeat" {
					kc, _ := strconv.Atoi(fs[1])
					repeats[uint32(kc)] = fs[2] == "1"
					continue
				}
				sym, _ := strconv.ParseUint(fs[3], 0, 32)
				_, quoted, _ := strings.Cut(strings.SplitN(sc.Text(), " ", 4)[3], " ")
				text, err := strconv.Unquote(quoted)
				if err != nil {
					t.Fatalf("bad golden text %s", quoted)
				}
				expect[fs[0]+" "+fs[1]+" "+fs[2]] = want{Keysym(sym), text}
			}

			combos := map[string][]string{
				"none": nil, "Shift": {"Shift"}, "Lock": {"Lock"}, "Shift+Lock": {"Shift", "Lock"},
				"Mod5": {"Mod5"}, "Shift+Mod5": {"Shift", "Mod5"}, "Control": {"Control"},
				"Mod2": {"Mod2"}, "Shift+Mod2": {"Shift", "Mod2"}, "Control+Mod1": {"Control", "Mod1"},
			}
			st := NewState(km)
			fails := 0
			for cname, mods := range combos {
				var mask uint32
				for _, m := range mods {
					mask |= 1 << km.ModIndex(m)
				}
				for group := 0; group < 2; group++ {
					st.UpdateMask(mask, 0, 0, uint32(group))
					for kc := uint32(8); kc < 256; kc++ {
						w := expect[fmt.Sprintf("%s %d %d", cname, group, kc)]
						if w.sym == 0x39c {
							// libxkbcommon 1.6 upper-cases MICRO SIGN to the
							// raw value 0x39c, which is not a valid keysym; we
							// give Greek_MU (U+039C) instead.
							w = want{0x7cc, "Μ"}
						}
						gotSym, gotText := st.Sym(kc), st.Text(kc)
						if gotSym != w.sym || gotText != w.text {
							fails++
							if fails <= 25 {
								t.Errorf("%s group %d key %d: got %v %q, want %v %q", cname, group, kc, gotSym, gotText, w.sym, w.text)
							}
						}
					}
				}
			}
			for kc, w := range repeats {
				if got := km.Repeats(kc); got != w && km.keys[kc] != nil {
					t.Errorf("Repeats(%d) = %v, want %v", kc, got, w)
				}
			}
			if fails > 25 {
				t.Errorf("%d mismatches in total", fails)
			}
		})
	}
}

func TestVirtualModifierMapping(t *testing.T) {
	km := load(t, "us.xkb")
	for name, want := range map[string]uint32{
		"Alt": 1 << ModMod1, "NumLock": 1 << ModMod2, "LevelThree": 1 << ModMod5,
		"Super": 1 << ModMod4, "LevelFive": 1 << ModMod3,
	} {
		i := km.ModIndex(name)
		if i < 8 {
			t.Fatalf("%s index %d", name, i)
		}
		if got := km.RealMods(1 << i); got != want {
			t.Errorf("%s maps to %#x, want %#x", name, got, want)
		}
	}
	st := NewState(km)
	st.UpdateMask(1<<ModMod1, 0, 0, 0)
	if !st.ModActive("Alt") || st.ModActive("Super") || !st.ModActive("mod1") {
		t.Error("ModActive wrong for Alt")
	}
}

func TestKeysymNames(t *testing.T) {
	for _, c := range []struct {
		name string
		sym  Keysym
		r    rune
	}{
		{"a", 0x61, 'a'}, {"EuroSign", 0x20ac, '€'}, {"Cyrillic_ef", 0x6c6, 'ф'},
		{"U1E9E", 0x1001e9e, 'ẞ'}, {"Return", 0xff0d, '\r'}, {"KP_5", 0xffb5, '5'},
		{"XF86AudioMute", 0x1008ff12, 0}, {"0x1008ff13", 0x1008ff13, 0}, {"dead_acute", 0xfe51, 0},
	} {
		k, ok := KeysymFromName(c.name)
		if !ok || k != c.sym {
			t.Errorf("KeysymFromName(%q) = %#x %v, want %#x", c.name, k, ok, c.sym)
		}
		if r := k.Rune(); r != c.r {
			t.Errorf("%s.Rune() = %q, want %q", c.name, r, c.r)
		}
	}
	if n := Keysym(0x20ac).Name(); n != "EuroSign" {
		t.Errorf("Name = %q", n)
	}
	if KeysymFromRune('ф') != 0x6c6 || KeysymFromRune('😀') != 0x101f600 {
		t.Error("KeysymFromRune")
	}
	if Keysym('a').ToUpper() != 'A' || Keysym(0x6c6).ToUpper() != 0x6e6 {
		t.Error("ToUpper")
	}
}

func TestParseErrors(t *testing.T) {
	for _, src := range []string{
		"", "xkb_keymap {", "xkb_keymap { xkb_types { type \"X\" { map[Shift] = Level0; }; }; };",
		"xkb_keymap { xkb_symbols { key <A> { [ a, \"b ] }; }; };",
	} {
		if _, err := Parse(src); err == nil {
			t.Errorf("Parse(%q) succeeded", src)
		}
	}
	// Truncations of a real keymap must fail cleanly, never panic.
	b, _ := os.ReadFile("testdata/us.xkb")
	for n := 0; n < len(b); n += 97 {
		Parse(string(b[:n]))
	}
}

func BenchmarkParse(b *testing.B) {
	src, _ := os.ReadFile("testdata/de.xkb")
	for i := 0; i < b.N; i++ {
		if _, err := Parse(string(src)); err != nil {
			b.Fatal(err)
		}
	}
}
