package textenc

import (
	"math"
	"strings"
	"sync"
	"unicode"
)

// The statistical guess among legacy encodings. Every model here is
// hand-written: letter lists from the languages' alphabets, with the
// most frequent letters weighted higher, and for the CJK encodings the
// ranges their standards set aside for frequently used characters
// (GB 2312 level 1, Big5's frequent block, JIS X 0208 level 1 and kana,
// KS X 1001 Hangul) plus short lists of very common characters.

// Score weights.
const (
	wCommon       = 2.0  // a frequent letter of the language
	wRest         = 1.0  // another letter of the language
	wWrongLetter  = -1.5 // a letter of the language's script it does not use
	wWrongScript  = -3.0 // a letter of another script
	wUnmapped     = -10.0
	wScriptChange = -3.0 // two adjacent letters of different scripts
	wCaseBump     = -2.0 // an uppercase letter right after a lowercase one
	wSymbol       = -2.0
	wMildSymbol   = -0.5
	wStrayMark    = -3.0 // a combining mark with no letter before it
	wBadForm      = -3.0 // a Hebrew final form inside a word, a Thai vowel out of place
	wSingle       = 2.0  // a one-letter word of the language
	wNotSingle    = -1.0 // a one-letter word the language does not have
	wGoodPunct    = 1.0  // quotation marks, dashes, ellipsis
	wConsonantRun = -2.0 // each consonant past four in a row
	wVowelRun     = -1.5 // each vowel past three in a row
	wSandwich     = -4.0 // a lone CJK character between two ASCII letters
	wPrefer       = 2.0
	softmaxTemp   = 2.0
	maxLegacyConf = 0.99
)

type script uint8

const (
	scrOther script = iota
	scrLatin
	scrCyrillic
	scrGreek
	scrHebrew
	scrArabic
	scrThai
)

func letterScript(r rune) script {
	switch {
	case r < 0x80:
		return scrLatin
	case unicode.Is(unicode.Latin, r):
		return scrLatin
	case unicode.Is(unicode.Cyrillic, r):
		return scrCyrillic
	case unicode.Is(unicode.Greek, r):
		return scrGreek
	case unicode.Is(unicode.Hebrew, r):
		return scrHebrew
	case unicode.Is(unicode.Arabic, r):
		return scrArabic
	case unicode.Is(unicode.Thai, r):
		return scrThai
	}
	return scrOther
}

type language struct {
	w      map[rune]float64 // non-ASCII letters, lowercase
	single map[rune]bool    // non-ASCII letters that are words alone
	script script
	whole  bool // every letter of the script is common
}

func newLang(s script, common, rest, singles string) *language {
	l := &language{w: map[rune]float64{}, single: map[rune]bool{}, script: s}
	for _, r := range singles {
		l.single[r] = true
	}
	for _, r := range rest {
		l.w[r] = wRest
	}
	for _, r := range common {
		l.w[r] = wCommon
	}
	return l
}

func (l *language) score(r, lower rune, s script) float64 {
	if w, ok := l.w[r]; ok {
		return w
	}
	if w, ok := l.w[lower]; ok {
		return w
	}
	if s == l.script {
		if l.whole {
			return wRest
		}
		return wWrongLetter
	}
	return wWrongScript
}

// wholeScript is a language that uses every letter of its script, the
// letters in common more often.
func wholeScript(s script, common string) *language {
	l := newLang(s, common, "", "")
	l.whole = true
	return l
}

type sbModel struct {
	enc   string
	prior float64
	langs []*language
	table *[256]sbInfo
}

type cjkModel struct {
	enc    string // the encoding decoded with
	prior  float64
	top    string // very common characters
	korean bool
}

var (
	legacyOnce sync.Once
	sbModels   []sbModel
	cjkModels  []cjkModel
	goodSymbol = map[rune]bool{}
	goodPunct  = map[rune]bool{}
	mildSymbol = map[rune]bool{}
)

func initLegacy() {
	for _, r := range "\u00A0•€£¥¢©®™°§·×†‡‰‹›№₪،؛؟฿ฯๆ" {
		goodSymbol[r] = true
	}
	for _, r := range "«»‘’‚“”„–—…¿¡" {
		goodPunct[r] = true
	}
	for _, r := range "±½¼¾²³¹µ¶ªº¬¨´¸¯÷˘˙˝˛ˇ˚ˆ˜" {
		mildSymbol[r] = true
	}
	western := []*language{
		newLang(scrLatin, "", "éèïñçüöäàâêôœæ", "à"),    // English loanwords
		newLang(scrLatin, "éèàçê", "âîôûùëïüÿœæ", "àô"), // French
		newLang(scrLatin, "äöüß", "", ""),               // German
		newLang(scrLatin, "áéíóñ", "úü", "óé"),          // Spanish
		newLang(scrLatin, "ãçéáóíõ", "âêôúà", "àéó"),    // Portuguese
		newLang(scrLatin, "àèéòù", "ìíóúî", "èé"),       // Italian
		newLang(scrLatin, "ëé", "èïöüáóú", "é"),         // Dutch
		newLang(scrLatin, "øæå", "éó", "åø"),            // Danish, Norwegian
		newLang(scrLatin, "äöå", "éšž", "åö"),           // Swedish, Finnish
		newLang(scrLatin, "áðéíóúýþæö", "", "áíó"),      // Icelandic
		newLang(scrLatin, "àèéíòóúç", "ïü", "éà"),       // Catalan
	}
	central := []*language{
		newLang(scrLatin, "áčéěířšůúýž", "ďňťó", ""),     // Czech
		newLang(scrLatin, "áäčďéíľĺňóôŕšťúýž", "", "äô"), // Slovak
		newLang(scrLatin, "ąćęłńóśźż", "", ""),           // Polish
		newLang(scrLatin, "áéíóöőúüű", "", ""),           // Hungarian
		newLang(scrLatin, "čšžćđ", "", "š"),              // Croatian, Slovenian, Bosnian
		newLang(scrLatin, "ăâîşţ", "", "î"),              // Romanian
	}
	baltic := []*language{
		newLang(scrLatin, "ąčęėįšųūž", "", "į"),  // Lithuanian
		newLang(scrLatin, "āčēģīķļņšūž", "", ""), // Latvian
		newLang(scrLatin, "äõöüšž", "", ""),      // Estonian
	}
	turkish := []*language{newLang(scrLatin, "çğıöşüİ", "âîû", "")}
	ru := newLang(scrCyrillic, "оеаинтсрвлкмдпу", "яызьбгчйхжшюцщэфъё", "вискоуяа")
	uk := newLang(scrCyrillic, "оаінеритвслкудмп", "яьзбгчхйжшюцщєїфґ", "івузаояйщ")
	bg := newLang(scrCyrillic, "оаеинтрсвлкдпмз", "ъяубгчйхжшюцщфь", "всиаоуя")
	sr := newLang(scrCyrillic, "оаеинсртјлвкдпу", "мзгбчњћшжђљцџхф", "исуаоказ")
	greek := []*language{newLang(scrGreek, "αεοιντσκυρπμληάέίόςήύώ", "βγδζθξφχψωϊϋΐΰ", "οηαήό")}
	sbModels = []sbModel{
		{enc: "windows-1252", prior: 1.5, langs: western},
		{enc: "ISO-8859-15", prior: -0.3, langs: western},
		{enc: "windows-1250", prior: 0.2, langs: central},
		{enc: "ISO-8859-2", prior: -1, langs: central},
		{enc: "windows-1257", prior: 0, langs: baltic},
		{enc: "windows-1254", prior: 0, langs: turkish},
		{enc: "windows-1251", prior: 0.5, langs: []*language{ru, uk, bg, sr}},
		{enc: "KOI8-R", prior: 0, langs: []*language{ru}},
		{enc: "KOI8-U", prior: -0.1, langs: []*language{ru, uk}},
		{enc: "IBM866", prior: -0.3, langs: []*language{ru}},
		{enc: "windows-1253", prior: 0, langs: greek},
		{enc: "ISO-8859-7", prior: -0.3, langs: greek},
		{enc: "windows-1255", prior: 0, langs: []*language{wholeScript(scrHebrew, "יוהלאמבתרנשעכד")}},
		{enc: "windows-1256", prior: 0, langs: []*language{wholeScript(scrArabic, "اليمونرتبعهدفكسقةأ")}},
		{enc: "windows-874", prior: 0, langs: []*language{wholeScript(scrThai, "")}},
	}
	const hanS = "的一是不了在人有我他这个们中来上大为和国地到以说时要就出会可也你对生能而子那得于着下自之年过发后作里用道行所然家种事成方多经么去法学如都同现当没动面起看定天分还进好小部其些主样理心她本前开但因只从想实"
	const hanT = "的一是不了在人有我他這個們中來上大為和國地到以說時要就出會可也你對生能而子那得於著下自之年過發後作裡用道行所然家種事成方多經麼去法學如都同現當沒動面起看定天分還進好小部其些主樣理心她本前開但因只從想實"
	const kana = "のにはをたがでてとしれさいかなるもすうっまくりらこよん"
	const hangul = "이다는의에가하고을서지기로한리사나자수어그도시들대있인정일아국해게으니요습를과것보면적라내만전"
	for i := range sbModels {
		m := &sbModels[i]
		m.table = buildSBTable(byName[m.enc], m.langs)
	}
	cjkModels = []cjkModel{
		{enc: "Shift_JIS", top: kana},
		{enc: "EUC-JP", top: kana},
		{enc: "gb18030", top: hanS},
		{enc: "Big5", top: hanT},
		{enc: "EUC-KR", top: hangul, korean: true},
	}
}

// pairScore scores script-specific rules on two adjacent non-ASCII
// characters: a Hebrew final form must end its word, and a Thai leading
// vowel must be followed by a consonant.
func pairScore(prev, r rune, isLetter, isMark bool) float64 {
	switch prev {
	case 'ך', 'ם', 'ן', 'ף', 'ץ':
		if isLetter && !isMark && r >= 0x05D0 && r <= 0x05EA {
			return wBadForm
		}
	}
	if prev >= 0x0E40 && prev <= 0x0E44 && !(r >= 0x0E01 && r <= 0x0E2E) {
		return wBadForm
	}
	return 0
}

const (
	classOther = iota
	classVowel
	classConsonant
)

// letterClass classes a letter of the Latin, Cyrillic or Greek script as
// a vowel or a consonant; other letters, and signs like the Cyrillic
// soft sign, are classOther.
func letterClass(r rune) int {
	l := unicode.ToLower(r)
	switch {
	case l < 0x80:
		if l >= 'a' && l <= 'z' {
			if strings.ContainsRune("aeiouy", l) {
				return classVowel
			}
			return classConsonant
		}
		return classOther
	case strings.ContainsRune(vowels, l):
		return classVowel
	case strings.ContainsRune("ьъ", l):
		return classOther
	case unicode.Is(unicode.Latin, l), unicode.Is(unicode.Cyrillic, l), unicode.Is(unicode.Greek, l):
		return classConsonant
	}
	return classOther
}

const vowels = "àáâãäåæèéêëìíîïòóôõöøùúûüýÿœāăąēėęěīįıōőūůűųаеёиоуыэюяіїєαεηιουωάέήίόύώϊϋΐΰ"

func symbolScore(r rune) float64 {
	switch {
	case goodPunct[r]:
		return wGoodPunct
	case goodSymbol[r], unicode.IsDigit(r), unicode.Is(unicode.Cf, r), unicode.IsSpace(r):
		return 0
	case mildSymbol[r]:
		return wMildSymbol
	}
	return wSymbol
}

// sbInfo is what sbScore needs to know about one byte in one
// single-byte encoding, worked out once per encoding.
type sbInfo struct {
	r      rune
	letter bool // a letter or combining mark
	mark   bool
	lower  bool
	upper  bool
	scr    script
	class  int
	base   float64   // score independent of the language
	lang   []float64 // score per language, for non-ASCII letters
	single []float64 // score per language as a one-letter word
}

func buildSBTable(e *Encoding, langs []*language) *[256]sbInfo {
	t := new([256]sbInfo)
	for b := range 256 {
		r := rune(b)
		if b >= 0x80 {
			r, _ = utf8DecodeOne(e.DecodeString([]byte{byte(b)}))
		}
		in := &t[b]
		in.r = r
		in.mark = unicode.IsMark(r)
		in.letter = unicode.IsLetter(r) || in.mark
		in.lower, in.upper = unicode.IsLower(r), unicode.IsUpper(r)
		in.scr = letterScript(r)
		in.class = letterClass(r)
		if b < 0x80 {
			continue
		}
		switch {
		case r == 0xFFFD || r <= 0x9F:
			in.base = wUnmapped
		case in.letter:
			lower := unicode.ToLower(r)
			in.lang = make([]float64, len(langs))
			in.single = make([]float64, len(langs))
			for i, l := range langs {
				in.lang[i] = l.score(r, lower, in.scr)
				in.single[i] = wNotSingle
				if l.single[lower] {
					in.single[i] = wSingle
				}
			}
		default:
			in.base = symbolScore(r)
		}
	}
	return t
}

func utf8DecodeOne(s string) (rune, int) {
	for _, r := range s {
		return r, len(s)
	}
	return 0xFFFD, 0
}

// sbScore scores sample read in a single-byte encoding (through its
// table) against the encoding's languages and returns the best
// language's score.
func sbScore(sample []byte, t *[256]sbInfo, nlangs int) float64 {
	acc := make([]float64, nlangs)
	base := 0.0
	prev := &t[' ']
	wordLen, cons, vows, shape := 0, 0, 0, 0.0
	wordHigh := false
	endWord := func() {
		if wordHigh {
			base += shape
		}
		cons, vows, shape, wordHigh = 0, 0, 0, false
		// A non-ASCII letter alone as a word: some languages have such
		// words (Italian "è", Russian "в"), most do not.
		if wordLen == 1 && prev.single != nil {
			for i, v := range prev.single {
				acc[i] += v
			}
		}
		wordLen = 0
	}
	for _, b := range sample {
		in := &t[b]
		high := b >= 0x80
		if in.letter {
			wordLen++
			wordHigh = wordHigh || high
			// Long runs of consonants or vowels are rare in Latin,
			// Cyrillic and Greek words, common in misdecoded text.
			switch in.class {
			case classConsonant:
				cons, vows = cons+1, 0
				if cons > 4 {
					shape += wConsonantRun
				}
			case classVowel:
				vows, cons = vows+1, 0
				if vows > 3 {
					shape += wVowelRun
				}
			}
		} else if prev.letter {
			endWord()
		}
		if high {
			base += in.base
			for i, v := range in.lang {
				acc[i] += v
			}
			if in.mark && !prev.letter {
				base += wStrayMark // a combining mark needs a base letter
			}
			if prev.r >= 0x80 {
				base += pairScore(prev.r, in.r, in.letter, in.mark)
			}
		}
		if in.letter && prev.letter && (high || prev.r >= 0x80) {
			if prev.scr != in.scr {
				base += wScriptChange
			} else if prev.lower && in.upper {
				base += wCaseBump
			}
		}
		prev = in
	}
	if prev.letter {
		endWord()
	}
	best := math.Inf(-1)
	for _, a := range acc {
		best = math.Max(best, a)
	}
	return base + best
}

// jisRowScore scores a JIS X 0208 row (1-94).
func jisRowScore(row int) float64 {
	switch {
	case row == 1:
		return 1
	case row == 2 || row == 3:
		return 0
	case row == 4 || row == 5: // kana
		return 3
	case row >= 6 && row <= 8, row == 13:
		return -0.5
	case row >= 16 && row <= 47: // level 1 kanji
		return 3
	case row >= 48 && row <= 84:
		return 1
	}
	return -1
}

// gbRowScore scores a GB 2312 row.
func gbRowScore(row int) float64 {
	switch {
	case row == 1:
		return 1
	case row == 3:
		return 0
	case row == 4 || row == 5: // kana: rare in Chinese
		return -1.5
	case row == 2, row >= 6 && row <= 9:
		return -0.5
	case row >= 16 && row <= 55: // level 1 hanzi
		return 3
	case row >= 56 && row <= 87:
		return 1
	}
	return -1
}

// krRowScore scores a KS X 1001 row.
func krRowScore(row int) float64 {
	switch {
	case row == 1:
		return 1
	case row >= 2 && row <= 12:
		return 0
	case row >= 16 && row <= 40: // Hangul
		return 3
	case row >= 42 && row <= 93: // Hanja: uncommon in modern text
		return -0.5
	case row >= 13 && row <= 15:
		return -1
	}
	return -3
}

func big5Score(v int) float64 {
	switch {
	case v >= 0xA140 && v <= 0xA1FE:
		return 1
	case v >= 0xA240 && v <= 0xA3FE:
		return 0
	case v >= 0xA440 && v <= 0xC67E: // frequently used characters
		return 3
	case v >= 0xC940 && v <= 0xF9D5: // less frequently used
		return 1
	}
	return -1.5
}

// cjkByteScore scores the byte structure of b, which decoded without
// error in enc, and reports whether it holds gb18030 four-byte
// sequences.
func cjkByteScore(enc string, b []byte) (score float64, fourByte bool) {
	for i := 0; i < len(b); {
		c := int(b[i])
		if c < 0x80 {
			i++
			continue
		}
		t := -1
		if i+1 < len(b) {
			t = int(b[i+1])
		}
		switch enc {
		case "Shift_JIS":
			switch {
			case c >= 0xA1 && c <= 0xDF: // half-width katakana
				score -= 0.5
				i++
				continue
			case c >= 0xF0 && c <= 0xF9: // user-defined
				score -= 3
			case c >= 0xFA:
				score -= 1
			case t >= 0:
				row := (c-0x81)*2 + 1
				if c >= 0xE0 {
					row = (c-0xC1)*2 + 1
				}
				if t >= 0x9F {
					row++
				}
				score += jisRowScore(row)
			}
			i += 2
		case "EUC-JP":
			switch {
			case c == 0x8E:
				score -= 0.5
				i += 2
			case c == 0x8F: // JIS X 0212
				score -= 1.5
				i += 3
			default:
				score += jisRowScore(c - 0xA0)
				i += 2
			}
		case "gb18030":
			switch {
			case t >= 0x30 && t <= 0x39:
				score -= 1
				fourByte = true
				i += 4
			case c >= 0xA1 && t >= 0xA1:
				score += gbRowScore(c - 0xA0)
				i += 2
			default: // GBK extension
				score -= 1.5
				i += 2
			}
		case "Big5":
			score += big5Score(c<<8 | t)
			i += 2
		case "EUC-KR":
			if c >= 0xA1 && t >= 0xA1 {
				score += krRowScore(c - 0xA0)
			} else { // Unified Hangul Code extension
				score -= 1
			}
			i += 2
		default:
			i++
		}
	}
	return score, fourByte
}

func isWide(r rune) bool { return r >= 0x1100 }

func isASCIILetter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }

// cjkRuneScore scores the decoded text: very common characters, and
// ASCII spaces between wide characters (usual in Korean, rare in
// Chinese and Japanese), and lone wide characters inside ASCII words
// (which is how Latin text misread as a CJK encoding looks).
func cjkRuneScore(m cjkModel, text string) float64 {
	score := 0.0
	var p2, p1 rune
	for _, r := range text {
		if m.top != "" && isWide(r) && strings.ContainsRune(m.top, r) {
			score += 1.5
		}
		if isWide(p1) && isASCIILetter(p2) && isASCIILetter(r) {
			score += wSandwich
		}
		if p1 == ' ' && isWide(p2) && isWide(r) {
			if m.korean {
				score++
			} else {
				score -= 0.5
			}
		}
		p2, p1 = p1, r
	}
	return score
}

type legacyCand struct {
	e     *Encoding
	score float64
	text  string // equal for candidates that decode the sample the same
}

// guessLegacy picks the legacy encoding sample fits best.
func guessLegacy(sample []byte, prefer *Encoding) (*Encoding, float64) {
	legacyOnce.Do(initLegacy)
	var cands []legacyCand
	gb, gbk := byName["gb18030"], byName["GBK"]
	add := func(e *Encoding, score float64, text string) {
		// GBK and gb18030 decode alike; Prefer may name either.
		if e == prefer || prefer == gbk && e == gb || prefer == gb && e == gbk {
			score += wPrefer
		}
		cands = append(cands, legacyCand{e, score, text})
	}
	// Two single-byte encodings read the sample the same when they agree
	// on every byte in it; sbKey records that as a string.
	var present [256]bool
	for _, b := range sample {
		present[b] = true
	}
	for _, m := range sbModels {
		key := make([]rune, 0, 128)
		for b := 0x80; b < 0x100; b++ {
			if present[b] {
				key = append(key, m.table[b].r)
			}
		}
		add(byName[m.enc], m.prior+sbScore(sample, m.table, len(m.langs)), "sb:"+string(key))
	}
	for _, m := range cjkModels {
		e := byName[m.enc]
		d := e.NewDecoder()
		d.Fatal = true
		out := d.Decode(nil, sample, false)
		if d.Err() != nil {
			continue
		}
		text := string(out)
		bs, four := cjkByteScore(m.enc, sample)
		if m.enc == "gb18030" && !four {
			e = gbk
		}
		add(e, m.prior+bs+cjkRuneScore(m, text), "mb:"+text)
	}
	best := 0
	for i, c := range cands {
		if c.score > cands[best].score {
			best = i
		}
	}
	// Softmax share of the best guess; encodings that decode the sample
	// to the same text are as right as the best and add to its share.
	var z, mass float64
	for _, c := range cands {
		p := math.Exp((c.score - cands[best].score) / softmaxTemp)
		z += p
		if c.text == cands[best].text {
			mass += p
		}
	}
	return cands[best].e, math.Min(mass/z, maxLegacyConf)
}
