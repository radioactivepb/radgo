package shape

import (
	"sort"
	"strings"
)

// Script and language tags, after HarfBuzz's hb-ot-tag.cc.

func newTagFromScript(script string) uint32 {
	switch script {
	case "Beng":
		return tagOf("bng2")
	case "Deva":
		return tagOf("dev2")
	case "Gujr":
		return tagOf("gjr2")
	case "Guru":
		return tagOf("gur2")
	case "Knda":
		return tagOf("knd2")
	case "Mlym":
		return tagOf("mlm2")
	case "Orya":
		return tagOf("ory2")
	case "Taml":
		return tagOf("tml2")
	case "Telu":
		return tagOf("tel2")
	case "Mymr":
		return tagOf("mym2")
	}
	return tagDFLT
}

func oldTagFromScript(script string) uint32 {
	switch script {
	case "":
		return tagDFLT
	case "Zmth":
		return tagOf("math")
	case "Hira", "Hrkt":
		return tagOf("kana")
	case "Laoo":
		return tagOf("lao ")
	case "Yiii":
		return tagOf("yi  ")
	case "Nkoo":
		return tagOf("nko ")
	case "Vaii":
		return tagOf("vai ")
	}
	if len(script) != 4 {
		return tagDFLT
	}
	return tagOf(script) | 0x20000000
}

func scriptTags(script string) []uint32 {
	var tags []uint32
	if t := newTagFromScript(script); t != tagDFLT {
		if t != tagOf("mym2") {
			tags = append(tags, t&^0xFF|'3')
		}
		tags = append(tags, t)
	}
	if t := oldTagFromScript(script); t != tagDFLT {
		tags = append(tags, t)
	}
	return tags
}

type langRange struct {
	lang          uint32
	offset, count int
}

const (
	ruleSubtag       = iota // a subtag appears before the limit
	ruleLangMatches         // rest of the tag starts with this, then '-' or the end
	ruleEqual               // rest of the tag equals this
	rulePrefixSubtag        // rest starts with prefix and the subtag appears
)

type complexRule struct {
	first     byte // 0: any language (checked first)
	kind      int
	arg, arg2 string
	tags      []uint32
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// subtagMatches is HarfBuzz's subtag_matches over s[from:limit].
func subtagMatches(s string, from, limit int, sub string) bool {
	if limit-from < len(sub) {
		return false
	}
	for {
		i := strings.Index(s[from:], sub)
		if i < 0 || from+i >= limit {
			return false
		}
		j := from + i + len(sub)
		if j >= len(s) || !isAlnum(s[j]) {
			return true
		}
		from = j
	}
}

func langMatches(s string, from, limit int, spec string) bool {
	if limit-from < len(spec) {
		return false
	}
	return strings.HasPrefix(s[from:], spec) && (from+len(spec) == len(s) || s[from+len(spec)] == '-')
}

func complexLanguage(s string, limit int) ([]uint32, bool) {
	if limit >= 7 {
		if p := strings.IndexByte(s, '-'); p >= 0 && p < limit && limit-p >= 5 {
			for _, r := range complexLangRules {
				if r.first == 0 && subtagMatches(s, p, limit, r.arg) {
					return r.tags, true
				}
			}
		}
	}
	if s == "" {
		return nil, false
	}
	for _, r := range complexLangRules {
		if r.first != s[0] {
			continue
		}
		ok := false
		switch r.kind {
		case ruleLangMatches:
			ok = langMatches(s, 1, limit, r.arg)
		case ruleEqual:
			ok = s[1:] == r.arg
		case rulePrefixSubtag:
			ok = strings.HasPrefix(s[1:], r.arg) && subtagMatches(s, 0, limit, r.arg2)
		}
		if ok {
			return r.tags, true
		}
	}
	return nil, false
}

func tagFromString(s string) uint32 {
	var b [4]byte
	for i := range b {
		b[i] = ' '
		if i < len(s) {
			b[i] = s[i]
		}
	}
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

func languageTags(s string, limit int) []uint32 {
	if tags, ok := complexLanguage(s, limit); ok {
		return tags
	}
	dashAt := strings.IndexByte(s, '-')
	ls := s
	if dashAt >= 0 && limit >= 6 {
		rest := s[dashAt+1:]
		extEnd := strings.IndexByte(rest, '-')
		n := len(rest)
		if extEnd >= 0 {
			n = extEnd
		}
		if n == 3 && rest[0] >= 'a' && rest[0] <= 'z' {
			ls = rest
		}
	}
	firstLen := len(ls)
	if d := strings.IndexByte(ls, '-'); d >= 0 {
		firstLen = d
	}
	// limit applies to s; ls is a suffix of s.
	if off := len(s) - len(ls); limit-off < firstLen {
		firstLen = max(0, limit-off)
	}
	lang := tagFromString(ls[:firstLen])
	switch firstLen {
	case 2:
		i := sort.Search(len(otLanguages2), func(i int) bool { return otLanguages2[i][0] >= lang })
		if i < len(otLanguages2) && otLanguages2[i][0] == lang {
			var tags []uint32
			for ; i < len(otLanguages2) && otLanguages2[i][0] == lang && otLanguages2[i][1] != 0; i++ {
				tags = append(tags, otLanguages2[i][1])
			}
			return tags
		}
	case 3:
		i := sort.Search(len(otLanguages3), func(i int) bool { return otLanguages3[i][0] >= lang })
		if i < len(otLanguages3) && otLanguages3[i][0] == lang {
			if otLanguages3[i][1] == 0 {
				return nil
			}
			return []uint32{otLanguages3[i][1]}
		}
		i = sort.Search(len(otLanguages3Multi), func(i int) bool { return otLanguages3Multi[i].lang >= lang })
		if i < len(otLanguages3Multi) && otLanguages3Multi[i].lang == lang {
			r := otLanguages3Multi[i]
			return otLanguages3MultiValues[r.offset : r.offset+r.count]
		}
		i = sort.Search(len(otLanguages3Blocked), func(i int) bool { return otLanguages3Blocked[i] >= lang })
		if i < len(otLanguages3Blocked) && otLanguages3Blocked[i] == lang {
			return nil
		}
		return []uint32{lang &^ 0x20202000}
	}
	end := dashAt
	if end < 0 {
		end = len(s)
	}
	if end == 3 {
		return []uint32{tagFromString(s[:3]) &^ 0x20202000}
	}
	return nil
}

// privateUseTag parses HarfBuzz's -hbsc / -hbot private-use subtags.
func privateUseTag(priv, prefix string, upper bool) (uint32, bool) {
	i := strings.Index(priv, prefix)
	if i < 0 {
		return 0, false
	}
	s := priv[i+len(prefix):]
	var t [4]byte
	if len(s) > 0 && s[0] == '-' {
		s = s[1:]
		if len(s) < 8 {
			return 0, false
		}
		for k := 0; k < 8; k++ {
			c := s[k]
			var v byte
			switch {
			case c >= '0' && c <= '9':
				v = c - '0'
			case c >= 'a' && c <= 'f':
				v = c - 'a' + 10
			case c >= 'A' && c <= 'F':
				v = c - 'A' + 10
			default:
				return 0, false
			}
			t[k/2] = t[k/2]<<4 | v
		}
	} else {
		n := 0
		for n < 4 && n < len(s) && isAlnum(s[n]) {
			c := s[n]
			if upper && c >= 'a' && c <= 'z' {
				c -= 32
			} else if !upper && c >= 'A' && c <= 'Z' {
				c += 32
			}
			t[n] = c
			n++
		}
		if n == 0 {
			return 0, false
		}
		for ; n < 4; n++ {
			t[n] = ' '
		}
	}
	tag := uint32(t[0])<<24 | uint32(t[1])<<16 | uint32(t[2])<<8 | uint32(t[3])
	if tag&0xDFDFDFDF == tagDFLT {
		tag ^= ^uint32(0xDFDFDFDF)
	}
	return tag, true
}

// normalizeLanguage lowercases a BCP 47 tag and turns '_' into '-', as
// hb_language_from_string does.
func normalizeLanguage(s string) string {
	b := []byte(s)
	for i, c := range b {
		switch {
		case c >= 'A' && c <= 'Z':
			b[i] = c + 32
		case c == '_':
			b[i] = '-'
		case c == '-' || isAlnum(c):
		default:
			return string(b[:i])
		}
	}
	return string(b)
}

// otTagsFromScriptAndLanguage returns the OpenType script and language
// system tags to try, best first.
func otTagsFromScriptAndLanguage(script, lang string) (scripts, langs []uint32) {
	needScript := true
	if lang != "" {
		limit := -1
		priv := ""
		if strings.HasPrefix(lang, "x-") {
			priv = lang
			limit = 0
		} else {
			for i := 1; i < len(lang); i++ {
				if lang[i-1] == '-' && i+1 < len(lang) && lang[i+1] == '-' {
					if lang[i] == 'x' {
						priv = lang[i:]
						if limit < 0 {
							limit = i - 1
						}
						break
					} else if limit < 0 {
						limit = i - 1
					}
				}
			}
			if limit < 0 {
				limit = len(lang)
			}
		}
		needLang := true
		if t, ok := privateUseTag(priv, "-hbsc", false); ok && priv != "" {
			scripts = []uint32{t}
			needScript = false
		}
		if t, ok := privateUseTag(priv, "-hbot", true); ok && priv != "" {
			langs = []uint32{t}
			needLang = false
		}
		if needLang {
			langs = languageTags(lang, limit)
		}
	}
	if needScript {
		scripts = scriptTags(script)
	}
	return scripts, langs
}

// normalizeScript title-cases an ISO 15924 code and folds aliases, as
// hb_script_from_string does.
func normalizeScript(s string) string {
	if len(s) < 4 {
		return ""
	}
	b := []byte(s[:4])
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		if i == 0 && c >= 'a' && c <= 'z' {
			c -= 32
		}
		b[i] = c
	}
	switch s := string(b); s {
	case "Qaai":
		return "Zinh"
	case "Qaac":
		return "Copt"
	case "Aran":
		return "Arab"
	case "Cyrs":
		return "Cyrl"
	case "Geok":
		return "Geor"
	case "Hans", "Hant":
		return "Hani"
	case "Jamo":
		return "Hang"
	case "Latf", "Latg":
		return "Latn"
	case "Syre", "Syrj", "Syrn":
		return "Syrc"
	default:
		return s
	}
}
