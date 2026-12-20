package shape

import (
	"sort"
	"sync"

	"git.radon.win/radon/radgo/radlib/unicode/bidi"
	"git.radon.win/radon/radgo/radlib/unicode/norm"
)

// General categories, numbered as in HarfBuzz.
const (
	gcControl = iota
	gcFormat
	gcUnassigned
	gcPrivateUse
	gcSurrogate
	gcLowercaseLetter
	gcModifierLetter
	gcOtherLetter
	gcTitlecaseLetter
	gcUppercaseLetter
	gcSpacingMark
	gcEnclosingMark
	gcNonSpacingMark
	gcDecimalNumber
	gcLetterNumber
	gcOtherNumber
	gcConnectPunct
	gcDashPunct
	gcClosePunct
	gcFinalPunct
	gcInitialPunct
	gcOtherPunct
	gcOpenPunct
	gcCurrencySymbol
	gcModifierSymbol
	gcMathSymbol
	gcOtherSymbol
	gcLineSeparator
	gcParagraphSeparator
	gcSpaceSeparator
)

func flag(gc uint8) uint32 { return 1 << gc }

func genCat(r rune) uint8 {
	if r < 0 || r > 0x10FFFF {
		return gcUnassigned
	}
	return genCatTable.Lookup(r)
}

func isMarkGC(gc uint8) bool {
	return gc == gcSpacingMark || gc == gcEnclosingMark || gc == gcNonSpacingMark
}

func isLetterGC(gc uint8) bool {
	return flag(gc)&(flag(gcLowercaseLetter)|flag(gcModifierLetter)|flag(gcOtherLetter)|
		flag(gcTitlecaseLetter)|flag(gcUppercaseLetter)) != 0
}

// isDefaultIgnorable follows HarfBuzz, which leaves out U+115F, U+1160,
// U+3164, U+FFA0 and U+1BCA0..1BCA3 so that fonts can draw them.
func isDefaultIgnorable(ch rune) bool {
	plane := ch >> 16
	if plane == 0 {
		switch ch >> 8 {
		case 0x00:
			return ch == 0x00AD
		case 0x03:
			return ch == 0x034F
		case 0x06:
			return ch == 0x061C
		case 0x17:
			return ch >= 0x17B4 && ch <= 0x17B5
		case 0x18:
			return ch >= 0x180B && ch <= 0x180F
		case 0x20:
			return (ch >= 0x200B && ch <= 0x200F) || (ch >= 0x202A && ch <= 0x202E) || (ch >= 0x2060 && ch <= 0x206F)
		case 0xFE:
			return (ch >= 0xFE00 && ch <= 0xFE0F) || ch == 0xFEFF
		case 0xFF:
			return ch >= 0xFFF0 && ch <= 0xFFF8
		}
		return false
	}
	switch plane {
	case 0x01:
		return ch >= 0x1D173 && ch <= 0x1D17A
	case 0x0E:
		return ch >= 0xE0000 && ch <= 0xE0FFF
	}
	return false
}

func isVariationSelector(r rune) bool {
	return (r >= 0xFE00 && r <= 0xFE0F) || (r >= 0xE0100 && r <= 0xE01EF)
}

func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// modifiedCCC is HarfBuzz's reordering of combining classes, so that
// Hebrew, Arabic, Thai, Lao and Tibetan marks sort the way fonts expect.
var modifiedCCCTable = func() (t [256]uint8) {
	for i := range t {
		t[i] = uint8(i)
	}
	hebrew := []uint8{22, 15, 16, 17, 23, 18, 19, 20, 21, 14, 24, 12, 25, 13, 10, 11, 26} // 10..26
	copy(t[10:], hebrew)
	arabic := []uint8{28, 29, 30, 31, 32, 33, 27, 34, 35} // 27..35
	copy(t[27:], arabic)
	t[36] = 36
	t[84], t[91] = 4, 5 // Telugu
	t[103], t[107] = 3, 107
	t[118], t[122] = 118, 122
	t[129], t[130], t[132] = 129, 132, 131
	return
}()

func modifiedCCC(r rune) uint8 {
	switch r {
	case 0x1A60, 0x0FC6:
		return 254
	case 0x0F39:
		return 127
	}
	return modifiedCCCTable[norm.CombiningClass(r)]
}

// Space fallback types.
const (
	notSpace         = 0
	spaceEM          = 1
	spaceEM2         = 2
	spaceEM3         = 3
	spaceEM4         = 4
	spaceEM5         = 5
	spaceEM6         = 6
	spaceEM16        = 16
	space4EM18       = 17
	spaceSpace       = 18
	spaceFigure      = 19
	spacePunctuation = 20
	spaceNarrow      = 21
)

func spaceFallbackType(r rune) uint8 {
	switch r {
	case 0x0020, 0x00A0:
		return spaceSpace
	case 0x2000, 0x2002:
		return spaceEM2
	case 0x2001, 0x2003, 0x3000:
		return spaceEM
	case 0x2004:
		return spaceEM3
	case 0x2005:
		return spaceEM4
	case 0x2006:
		return spaceEM6
	case 0x2007:
		return spaceFigure
	case 0x2008:
		return spacePunctuation
	case 0x2009:
		return spaceEM5
	case 0x200A:
		return spaceEM16
	case 0x202F:
		return spaceNarrow
	case 0x205F:
		return space4EM18
	}
	return notSpace
}

func mirror(r rune) rune {
	if m, ok := bidi.Mirror(r); ok {
		return m
	}
	return r
}

func verticalCharFor(u rune) rune {
	switch u {
	case 0x2013:
		return 0xfe32
	case 0x2014:
		return 0xfe31
	case 0x2025:
		return 0xfe30
	case 0x2026:
		return 0xfe19
	case 0x3001:
		return 0xfe11
	case 0x3002:
		return 0xfe12
	case 0x3008:
		return 0xfe3f
	case 0x3009:
		return 0xfe40
	case 0x300a:
		return 0xfe3d
	case 0x300b:
		return 0xfe3e
	case 0x300c:
		return 0xfe41
	case 0x300d:
		return 0xfe42
	case 0x300e:
		return 0xfe43
	case 0x300f:
		return 0xfe44
	case 0x3010:
		return 0xfe3b
	case 0x3011:
		return 0xfe3c
	case 0x3014:
		return 0xfe39
	case 0x3015:
		return 0xfe3a
	case 0x3016:
		return 0xfe17
	case 0x3017:
		return 0xfe18
	case 0xfe4f:
		return 0xfe34
	case 0xff01:
		return 0xfe15
	case 0xff08:
		return 0xfe35
	case 0xff09:
		return 0xfe36
	case 0xff0c:
		return 0xfe10
	case 0xff1a:
		return 0xfe13
	case 0xff1b:
		return 0xfe14
	case 0xff1f:
		return 0xfe16
	case 0xff3b:
		return 0xfe47
	case 0xff3d:
		return 0xfe48
	case 0xff3f:
		return 0xfe33
	case 0xff5b:
		return 0xfe37
	case 0xff5d:
		return 0xfe38
	}
	return u
}

// Hangul syllable constants.
const (
	hangulSBase  = 0xAC00
	hangulLBase  = 0x1100
	hangulVBase  = 0x1161
	hangulTBase  = 0x11A7
	hangulLCount = 19
	hangulVCount = 21
	hangulTCount = 28
	hangulNCount = hangulVCount * hangulTCount
	hangulSCount = hangulLCount * hangulNCount
)

// decompose returns the one-level canonical decomposition of ab: two code
// points, or one and 0 for a singleton.
func decompose(ab rune) (a, b rune, ok bool) {
	if si := ab - hangulSBase; si >= 0 && si < hangulSCount {
		if ti := si % hangulTCount; ti != 0 {
			return hangulSBase + (si - ti), hangulTBase + ti, true
		}
		return hangulLBase + si/hangulNCount, hangulVBase + (si%hangulNCount)/hangulTCount, true
	}
	i := sort.Search(len(decompTable), func(i int) bool { return rune(decompTable[i][0]) >= ab })
	if i == len(decompTable) || rune(decompTable[i][0]) != ab {
		return 0, 0, false
	}
	return rune(decompTable[i][1] &^ (1 << 31)), rune(decompTable[i][2]), true
}

var (
	composeOnce sync.Once
	composeMap  map[uint64]rune
)

// compose returns the primary composite of a and b.
func compose(a, b rune) (rune, bool) {
	if li := a - hangulLBase; li >= 0 && li < hangulLCount {
		if vi := b - hangulVBase; vi >= 0 && vi < hangulVCount {
			return hangulSBase + (li*hangulVCount+vi)*hangulTCount, true
		}
		return 0, false
	}
	if si := a - hangulSBase; si >= 0 && si < hangulSCount && si%hangulTCount == 0 {
		if ti := b - hangulTBase; ti > 0 && ti < hangulTCount {
			return a + ti, true
		}
		return 0, false
	}
	composeOnce.Do(func() {
		composeMap = make(map[uint64]rune, 1000)
		for _, d := range decompTable {
			if d[1]&(1<<31) != 0 {
				composeMap[uint64(d[1]&^(1<<31))<<32|uint64(d[2])] = rune(d[0])
			}
		}
	})
	c, ok := composeMap[uint64(a)<<32|uint64(b)]
	return c, ok
}

// scriptOf returns the ISO 15924 code of r's Script property.
func scriptOf(r rune) string {
	if r < 0 || r > 0x10FFFF {
		return "Zzzz"
	}
	return scriptCodes[scriptTable.Lookup(r)]
}

// horizontalDirection is HarfBuzz's hb_script_get_horizontal_direction:
// RTL, LTR or 0 for scripts written both ways.
func horizontalDirection(script string) Direction {
	switch script {
	case "Arab", "Hebr", "Syrc", "Thaa", "Cprt", "Khar", "Phnx", "Nkoo", "Lydi",
		"Avst", "Armi", "Phli", "Prti", "Sarb", "Orkh", "Samr", "Mand", "Merc",
		"Mero", "Mani", "Mend", "Nbat", "Narb", "Palm", "Phlp", "Hatr", "Adlm",
		"Rohg", "Sogo", "Sogd", "Elym", "Chrs", "Yezi", "Ougr", "Gara", "Sidt":
		return RTL
	case "Hung", "Ital", "Runr", "Tfng":
		return 0
	}
	return LTR
}
