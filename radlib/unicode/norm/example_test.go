package norm_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/unicode/norm"
)

// Normalize before comparing or storing user text, so that an accented e
// typed as one code point and as "e" plus a combining acute accent compare
// equal.
func Example() {
	composed := "caf\u00e9"    // U+00E9 as one code point
	decomposed := "cafe\u0301" // e + COMBINING ACUTE ACCENT
	fmt.Println(composed == decomposed)
	fmt.Println(norm.NFC.String(composed) == norm.NFC.String(decomposed))
	fmt.Printf("%+q\n", norm.NFD.String(composed))
	// Output:
	// false
	// true
	// "cafe\u0301"
}

// The compatibility forms also fold formatting variants such as ligatures
// and full-width letters.
func ExampleForm_String_compatibility() {
	fmt.Println(norm.NFKC.String("\ufb01le \uff21\uff22\uff23 \u2460"))
	fmt.Printf("%+q\n", norm.NFC.String("\ufb01le \uff21\uff22\uff23 \u2460"))
	// Output:
	// file ABC 1
	// "\ufb01le \uff21\uff22\uff23 \u2460"
}

func ExampleForm_IsNormalString() {
	fmt.Println(norm.NFC.IsNormalString("cafe\u0301"), norm.NFD.IsNormalString("cafe\u0301"))
	// Output: false true
}

func ExampleForm_AppendString() {
	buf := []byte("name=")
	buf = norm.NFC.AppendString(buf, "Zoe\u0308")
	fmt.Printf("%+q\n", buf)
	// Output: "name=Zo\u00eb"
}

func ExampleDecomposition() {
	fmt.Printf("%U\n", norm.Decomposition('\u00e9', false))
	fmt.Printf("%U\n", norm.Decomposition('\uac00', false))
	fmt.Printf("%U %v\n", norm.Decomposition('\ufb01', true), norm.Decomposition('\ufb01', false) == nil)
	fmt.Println(norm.CombiningClass('\u0301'), norm.CombiningClass('a'))
	// Output:
	// [U+0065 U+0301]
	// [U+1100 U+1161]
	// [U+0066 U+0069] true
	// 230 0
}

// Compose joins a combining mark to the character before it, one step of
// composition, as a terminal does when a mark arrives after its base.
func ExampleCompose() {
	c, ok := norm.Compose('e', 0x0301) // e + COMBINING ACUTE ACCENT
	fmt.Printf("%U %v\n", c, ok)
	lv, _ := norm.Compose(0x1100, 0x1161) // Hangul jamo G + A
	lvt, _ := norm.Compose(lv, 0x11A8)    // + trailing G
	fmt.Printf("%c %c\n", lv, lvt)
	_, ok = norm.Compose(0x0915, 0x093C) // U+0958 is excluded from NFC
	fmt.Println(ok)
	// Output:
	// U+00E9 true
	// 가 각
	// false
}
