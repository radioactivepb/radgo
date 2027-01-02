package subtitle

// The character sets of teletext, ETSI EN 300 706 clause 15.

import "strings"

// charset is how the codes of a page are read.
type charset struct {
	alphabet    []rune       // from 0x20 to 0x7f, nil for Latin
	national    string       // the Latin characters that differ
	supplement  *[6][16]rune // G2
	rightToLeft bool
}

// The codes whose characters the national option sets of Latin replace.
const nationalCodes = "#$@[\\]^_`{|}~"

// The Latin national option sets, in the order of nationalCodes.
const (
	english    = "£$@←½→↑#—¼‖¾÷"
	french     = "éïàëêùî#èâôûç"
	swedish    = "#¤ÉÄÖÅÜ_éäöåü"
	czech      = "#ůčťžýířéáěúš"
	german     = "#$§ÄÖÜ^_°äöüß"
	spanish    = "ç$¡áéíóú¿üñèà"
	italian    = "£$é°ç→↑#ùàòèì"
	polish     = "#ńąŻŚŁćóężśłź"
	rumanian   = "#¤ŢÂŞĂÎıţâşăî"
	croatian   = "#ËČĆŽĐŠëčćžđš"
	estonian   = "#õŠÄÖŽÜÕšäöžü"
	lithuanian = "#$ŠėęŽčūšąųžį"
	turkish    = "₺ğİŞÖÇÜĞışöçü"
)

// The other alphabets.
var (
	serbian   = []rune(" !\"#$%&'()*+,-./0123456789:;<=>?ЧАБЦДЕФГХИЈКЛМНОПЌРСТУВЃЉЊЗЋЖЂШЏчабцдефгхијклмнопќрстувѓљњзћжђш■")
	russian   = []rune(" !\"#$%ы'()*+,-./0123456789:;<=>?ЮАБЦДЕФГХИЙКЛМНОПЯРСТУЖВЬЪЗШЭЩЧЫюабцдефгхийклмнопярстужвьъзшэщч■")
	ukrainian = []rune(" !\"#$%ї'()*+,-./0123456789:;<=>?ЮАБЦДЕФГХИЙКЛМНОПЯРСТУЖВЬІЗШЄЩЧЇюабцдефгхийклмнопярстужвьізшєщч■")
	greek     = []rune(" !\"#$%&'()*+,-./0123456789:;«=»?ΐΑΒΓΔΕΖΗΘΙΚΛΜΝΞΟΠΡ΄ΣΤΥΦΧΨΩΪΫάέήίΰαβγδεζηθικλμνξοπρςστυφχψωϊϋόύώ■")
	hebrew    = []rune(" !\"£$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ←½→↑#אבגדהוזחטיךכלםמןנסעףפץצקרשת₪‖¾÷■")
)

// Arabic teletext sends the shape that a letter has where it stands, and in
// the order that it is seen. Here the shapes are the letters, which the
// renderer shapes again. The tail that ends a wide letter is therefore
// dropped, and the ligature of lam and alef is read as its two letters.
var arabic = []rune(" !\"£$%\ufe73ي()*+،-./0123456789:؛<=>؟" +
	"ةءببتتااب" + "ةتثجحخد" +
	"ذرزسشصضطظعغثجحخ#" +
	"ـفقكلمنهوىيثجحخي" +
	"ىعغففققكللممنن\ufefb■")

// The supplementary sets, columns 2 to 7 of sixteen characters each. Column 4
// holds the diacritical marks.
func g2Set(columns ...string) *[6][16]rune {
	var t [6][16]rune
	for i, c := range columns {
		copy(t[i][:], []rune(c))
	}
	return &t
}

const marks = " `´ˆ˜¯˘˙¨.˚¸_˝˛ˇ"

var (
	latinG2 = g2Set(" ¡¢£$¥#§¤‘“«←↑→↓", "°±²³×µ¶·÷’”»¼½¾¿", marks,
		"―¹®©™♪€‰α   ⅛⅜⅝⅞", "ΩÆĐªĦ ĲĿŁØŒºÞŦŊŉ", "ĸæđðħıĳŀłøœßþŧŋ■")
	cyrillicG2 = g2Set(" ¡¢£$¥ § ‘“«←↑→↓", "°±²³×µ¶·÷’”»¼½¾¿", marks,
		"―¹®©™♪€‰αŁłß⅛⅜⅝⅞", "DEFGIJKLNQRSUVWZ", "defgijklnqrsuvwz")
	greekG2 = g2Set(" ab£ehi§:‘“k←↑→↓", "°±²³xmnp÷’”t¼½¾x", marks,
		"?¹®©™♪€‰αΊΎΏ⅛⅜⅝⅞", "CDFGJLQRSUVWYZΆΉ", "cdfgjlqrsuvwyzΈ■")
	// The last three of the second column are shapes of heh, and the one
	// before them is a lam and alef.
	arabicG2 = g2Set(" عآأؤإئئچچچپپپژگ", "٠١٢٣٤٥٦٧٨٩غغ\ufefbههه",
		"àABCDEFGHIJKLMNO", "PQRSTUVWXYZëêùîع", "éabcdefghijklmno", "pqrstuvwxyzâôûç ")
)

// languageSet is the region of table 32 that a language needs when the stream
// does not say, and the national option where the page's own bits can't tell.
var languageSet = map[string]struct{ region, national int }{
	"pol": {1, -1}, "tur": {2, -1},
	"hrv": {3, -1}, "scr": {3, -1}, "slv": {3, -1}, "ron": {3, -1}, "rum": {3, -1},
	"est": {4, -1}, "lav": {4, -1}, "lit": {4, -1},
	"rus": {4, 4}, "bul": {4, 4}, "ukr": {4, 5},
	"gre": {6, 7}, "ell": {6, 7}, "heb": {10, 5},
	"ara": {8, -1}, "fas": {8, -1}, "per": {8, -1},
}

// charset returns the sets that the page is written in.
func (d *TeletextDecoder) charset() charset {
	region, national := 0, int(d.national)
	designation := d.pageSet
	if designation < 0 {
		designation = d.magSet[d.page>>8&7]
	}
	switch {
	case designation >= 0:
		region = designation >> 3
		// A magazine's designation holds for pages that have their own
		// bits for the national option.
		if d.pageSet >= 0 {
			national = designation & 7
		}
	default:
		if l, ok := languageSet[strings.ToLower(d.language)]; ok {
			region = l.region
			if l.national >= 0 {
				national = l.national
			}
		}
	}

	c := charset{supplement: latinG2}
	latin := [8]string{english, german, swedish, italian, french, spanish, czech, english}
	switch region {
	case 1:
		latin[0], latin[5] = polish, spanish
	case 2:
		latin[6] = turkish
	case 3:
		latin[5], latin[7] = croatian, rumanian
	case 4:
		latin[2], latin[3] = estonian, lithuanian
		switch national {
		case 0:
			c.alphabet, c.supplement = serbian, cyrillicG2
		case 4:
			c.alphabet, c.supplement = russian, cyrillicG2
		case 5:
			c.alphabet, c.supplement = ukrainian, cyrillicG2
		}
	case 6:
		latin[6] = turkish
		if national == 7 {
			c.alphabet, c.supplement = greek, greekG2
		}
	case 8:
		c.supplement = arabicG2
		if national == 7 {
			c.alphabet, c.rightToLeft = arabic, true
		}
	case 10:
		c.supplement = arabicG2
		switch national {
		case 5:
			c.alphabet, c.rightToLeft = hebrew, true
		case 7:
			c.alphabet, c.rightToLeft = arabic, true
		}
	}
	c.national = latin[national&7]
	return c
}

// g0 returns the character of a code of a page's rows, 0x20 to 0x7f.
func (c charset) g0(b byte) rune {
	if c.alphabet != nil {
		return c.alphabet[b-0x20]
	}
	if i := strings.IndexByte(nationalCodes, b); i >= 0 {
		for _, r := range c.national {
			if i == 0 {
				return r
			}
			i--
		}
	}
	return c.plain(b)
}

// plain returns the character of a code without the national option, which
// is what packets 26 ask for.
func (c charset) plain(b byte) rune {
	if c.alphabet != nil {
		return c.alphabet[b-0x20]
	}
	switch b {
	case 0x24:
		return '¤'
	case 0x7f:
		return '■'
	}
	return rune(b)
}

func (c charset) g2(b byte) rune {
	if r := c.supplement[b>>4-2][b&15]; r != 0 {
		return r
	}
	return ' '
}

// composed are the letters that exist with each diacritical mark, as pairs of
// the plain letter and the marked one, by the mark's place in column 4.
var composed = [16]string{
	1:  "AÀEÈIÌOÒUÙaàeèiìoòuù",
	2:  "AÁCĆEÉIÍLĹNŃOÓRŔSŚUÚYÝZŹaácćeéiílĺnńoórŕsśuúyýzź",
	3:  "AÂCĈEÊGĜHĤIÎJĴOÔSŜUÛWŴYŶaâcĉeêgĝhĥiîjĵoôsŝuûwŵyŷ",
	4:  "AÃIĨNÑOÕUŨaãiĩnñoõuũ",
	5:  "AĀEĒIĪOŌUŪaāeēiīoōuū",
	6:  "AĂEĔGĞIĬOŎUŬaăeĕgğiĭoŏuŭ",
	7:  "CĊEĖGĠIİZŻcċeėgġzż",
	8:  "AÄEËIÏOÖUÜYŸaäeëiïoöuüyÿ",
	10: "AÅUŮaåuů",
	11: "CÇGĢKĶLĻNŅRŖSŞTŢcçgģkķlļnņrŗsştţ",
	13: "OŐUŰoőuű",
	14: "AĄEĘIĮUŲaąeęiįuų",
	15: "CČDĎEĚLĽNŇRŘSŠTŤZŽcčdďeělľnňrřsštťzž",
}

// compose returns a letter with a diacritical mark, or the letter alone where
// the two make none.
func compose(letter rune, mark int) rune {
	pairs := []rune(composed[mark&15])
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] == letter {
			return pairs[i+1]
		}
	}
	return letter
}
