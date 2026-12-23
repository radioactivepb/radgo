package sysfont

import (
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/intl/locale"
)

// scriptLetters are the letters a font must contain to be taken as
// supporting a language written in the script (ISO 15924). fontconfig
// has a list per language (its .orth files); the script's common letters
// are enough to tell a font made for another script. A script that is
// not here ranks no fonts.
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
// "zh-tw"): "" when its script has no list, the Latin ones when the
// language is not known.
func langLetters(lang string) string {
	if lang == "" {
		return ""
	}
	t, err := locale.Parse(lang)
	if err != nil || t.Language == "" || t.Language == "und" {
		return ""
	}
	if t, err = t.Maximize(); err != nil {
		return ""
	}
	if t.Script == "" {
		return scriptLetters["Latn"]
	}
	return scriptLetters[t.Script]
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
	return NewIndex(nil, nil) // not a platform with fontconfig
}

// lacks reports whether family is installed and none of its fonts has
// all of letters.
func (x *Index) lacks(family, letters string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	fonts := x.byFamily[foldKey(family)]
next:
	for _, i := range fonts {
		set := x.set(i)
		for _, r := range letters {
			if !set.Contains(r) {
				continue next
			}
		}
		return false
	}
	return len(fonts) > 0
}
