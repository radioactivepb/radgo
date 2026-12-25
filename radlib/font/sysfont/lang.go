package sysfont

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/intl/locale"
)

// scriptLetters are the letters a font must contain to be taken as
// supporting a language written in the script (ISO 15924). fontconfig
// has a list per language (its .orth files); the script's common letters
// are enough to tell a font made for another script. A script that is
// not here counts as Latn.
var scriptLetters = map[string]string{
	"Latn": "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz",
	"Cyrl": "АБВГДЕЖЗИКЛМНОПРСТУФХЦЧШабвгдежзиклмнопрстуфхцчш",
	"Grek": "ΑΒΓΔΕΖΗΘΙΚΛΜΝΞΟΠΡΣΤΥΦΧΨΩαβγδεζηθικλμνξοπρστυφχψως",
	"Arab": "ابتجحخدذرزسشصضطظعغفقلمنهو",
	"Hebr": "אבגדהוזחטיכלמנסעפצקרשת",
	"Armn": "ԱԲԳԴԵԶաբգդեզ",
	"Geor": "აბგდევზთიკლმნ",
	"Ethi": "ሀለመሰረበተነአከ",
	"Deva": "अआइकखगचजटतदनपबमयरलवसह",
	"Beng": "অআইকখগচজটতদনপবমযরলসহ",
	"Guru": "ਅਆਇਕਖਗਚਜਟਤਦਨਪਬਮਯਰਲਵਸਹ",
	"Gujr": "અઆઇકખગચજટતદનપબમયરલવસહ",
	"Orya": "ଅଆଇକଖଗଚଜଟତଦନପବମଯରଲସହ",
	"Taml": "அஆஇகஙசஜடதநபமயரலவ",
	"Telu": "అఆఇకఖగచజటతదనపబమయరలవసహ",
	"Knda": "ಅಆಇಕಖಗಚಜಟತದನಪಬಮಯರಲವಸಹ",
	"Mlym": "അആഇകഖഗചജടതദനപബമയരലവസഹ",
	"Sinh": "අආඇකගචජටතදනපබමයරලවසහ",
	"Thai": "กขคงจชดตถทนบปพมยรลวสหอ",
	"Laoo": "ກຂຄງຈສຊຍດຕຖທນບປຜຝພຟມຢຣລວຫອ",
	"Thaa": "ހށނރބޅކއވމފދތލގސޑ",
	"Syrc": "ܐܒܓܕܗܘܙܚܛܝܟܠܡܢ",
	"Nkoo": "ߊߋߌߍߎߏߐߓߔߕߖߗ",
	"Tfng": "ⴰⴱⴳⴷⴹⴻⴼⴽⵀⵃ",
	"Cher": "ᎠᎡᎢᎣᎤᎥᎦᎧᎨᎩ",
	"Cans": "ᐃᐅᐊᐱᐳᐸᑎᑐᑕᑭᑯᑲ",
	"Olck": "ᱚᱛᱜᱝᱞᱟᱠᱡᱢᱣ",
	"Mtei": "ꯀꯁꯂꯃꯄꯅꯆꯇ",
	"Yiii": "ꀀꀁꀂꀃꀄꀅ",
	"Mong": "ᠠᠡᠢᠣᠤᠥᠦᠨᠪ",
	"Tibt": "ཀཁགངཅཆཇཉཏཐདནཔཕབམ",
	"Mymr": "ကခဂငစဆဇညတထဒနပဖဗမယရလဝသဟ",
	"Khmr": "កខគងចឆជញតថទនបផពមយរលវសហ",
	"Jpan": "あいうえおかきくけこアイウエオカキクケコ日本語人年",
	"Kore": "가나다라마바사아자차카타파하한글",
	"Hans": "们这国说时门东车么与",
	"Hant": "們這國說時門東車麼與你",
}

// langLetters returns the letters for lang in fontconfig's form ("en",
// "zh-tw"): the Latin ones when the language is not known or its
// script has no list, "" when there is no language.
func langLetters(lang string) string {
	if lang == "" {
		return ""
	}
	t, err := locale.Parse(lang)
	if err != nil || t.Language == "" || t.Language == "und" {
		return ""
	}
	if t, err = t.Canonical().Maximize(); err != nil {
		return ""
	}
	return cmp.Or(scriptLetters[t.Script], scriptLetters["Latn"])
}

// configRegions are the languages fontconfig tells apart by region (its
// .orth files with a territory).
var configRegions = map[string]string{
	"az": "az ir", "ber": "dz ma", "ku": "am iq ir tr", "mn": "cn mn", "pa": "pk", "pap": "an aw",
	"ps": "af pk", "ti": "er et", "zh": "cn hk mo sg tw",
}

// configLang returns lang, in fontconfig's form, as fontconfig names the
// language of a locale: "ja" for "ja-jp", because rules test for "ja",
// but "zh-tw" for "zh-tw". It is "" when lang does not start with a
// language.
func configLang(lang string) string {
	parts := strings.Split(lang, "-")
	if n := len(parts[0]); n < 2 || n > 3 || strings.Trim(parts[0], "abcdefghijklmnopqrstuvwxyz") != "" {
		return ""
	}
	if parts[0] == "und" {
		return lang // "und-zsye" is emoji
	}
	regions := strings.Fields(configRegions[parts[0]])
	other := ""
	if parts[0] == "zh" && slices.Contains(parts, "hans") {
		regions, other = []string{"cn", "sg"}, "-cn"
	} else if parts[0] == "zh" && slices.Contains(parts, "hant") {
		regions, other = []string{"hk", "mo", "tw"}, "-tw"
	}
	for _, p := range parts[1:] {
		if slices.Contains(regions, p) {
			return parts[0] + "-" + p
		}
	}
	return parts[0] + other
}

// installed is an Index over the fonts of the last Scan without
// arguments, for asking what a family contains.
var installed atomic.Pointer[Index]

// scanMu lets one goroutine at a time scan for installedFonts.
var scanMu sync.Mutex

// installedFonts returns installed, scanning if nothing has yet. A
// variable for tests.
var installedFonts = func() *Index {
	if x := installed.Load(); x != nil {
		return x
	}
	scanMu.Lock()
	defer scanMu.Unlock()
	if x := installed.Load(); x != nil {
		return x
	}
	Scan()
	if x := installed.Load(); x != nil {
		return x
	}
	return NewIndex(nil, nil) // a platform whose scan is not kept
}

// has reports whether family is installed.
func (x *Index) has(family string) bool { return len(x.byFamily[foldKey(family)]) > 0 }

// inFolders reports whether a face of family was found in a font
// directory, not only in the system's list of fonts.
func (x *Index) inFolders(family string) bool {
	return slices.ContainsFunc(x.named(family), func(i int) bool { return !x.fonts[i].registered })
}

// lacks reports whether family is installed and none of its fonts has
// all of letters.
func (x *Index) lacks(family, letters string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	fonts := x.named(family)
	for _, i := range fonts {
		if x.containsAll(i, letters) {
			return false
		}
	}
	return len(fonts) > 0
}
