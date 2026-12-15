package sfnt

import (
	"unicode/utf16"
)

// NameID identifies a string in the name table.
type NameID uint16

// Name IDs of the commonly used name table strings (OpenType name table,
// name IDs 0 to 17).
const (
	NameCopyright         NameID = 0
	NameFamily            NameID = 1
	NameSubfamily         NameID = 2
	NameUniqueID          NameID = 3
	NameFull              NameID = 4
	NameVersion           NameID = 5
	NamePostScript        NameID = 6
	NameTypographicFamily NameID = 16
	NameTypographicSubfam NameID = 17
)

// Name returns a string from the name table, or "" when absent. Records
// are preferred in this order: Unicode-platform records and English
// (US) Windows records (Unicode or symbol encodings), then English Mac
// Roman ones, then Windows records in other languages, then Mac Roman
// ones in other languages.
func (f *Font) Name(id NameID) string {
	n := f.tables[tag("name")]
	count := int(n.u16(2))
	strs := n.from(int(n.u16(4)))
	// Only the winning record is decoded: records may all alias one 64 KB
	// string, and decoding each candidate cost records x 64 KB (#276).
	var best data
	bestScore, bestMac := 0, false
	for i := 0; i < count && bestScore < 4; i++ {
		r := 6 + 12*i
		pid, eid, lang, nid := n.u16(r), n.u16(r+2), n.u16(r+4), NameID(n.u16(r+6))
		if nid != id {
			continue
		}
		raw := strs.slice(int(n.u16(r+10)), int(n.u16(r+8)))
		if raw == nil {
			continue
		}
		score, mac := 0, false
		switch {
		case pid == 3 && (eid == 0 || eid == 1 || eid == 10), pid == 0:
			// Windows symbol fonts (encoding 0) name themselves in
			// UTF-16 too, as HarfBuzz and fontconfig read them.
			score = 2
			if pid == 3 && lang == 0x409 || pid == 0 {
				score = 4 // the best possible: stop looking
			}
		case pid == 1 && eid == 0:
			score, mac = 1, true
			if lang == 0 {
				score = 3
			}
		default:
			continue
		}
		if score > bestScore {
			best, bestScore, bestMac = raw, score, mac
		}
	}
	switch {
	case bestScore == 0:
		return ""
	case bestMac:
		return macRoman(best)
	}
	return utf16BE(best)
}

func utf16BE(b data) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = b.u16(2 * i)
	}
	return string(utf16.Decode(u))
}

// macRoman decodes Mac OS Roman; bytes above 0x7f map through a table.
func macRoman(b data) string {
	r := make([]rune, len(b))
	for i, c := range b {
		if c < 0x80 {
			r[i] = rune(c)
		} else {
			r[i] = macRomanHigh[c-0x80]
		}
	}
	return string(r)
}

var macRomanHigh = [128]rune{
	'Ä', 'Å', 'Ç', 'É', 'Ñ', 'Ö', 'Ü', 'á', 'à', 'â', 'ä', 'ã', 'å', 'ç', 'é', 'è',
	'ê', 'ë', 'í', 'ì', 'î', 'ï', 'ñ', 'ó', 'ò', 'ô', 'ö', 'õ', 'ú', 'ù', 'û', 'ü',
	'†', '°', '¢', '£', '§', '•', '¶', 'ß', '®', '©', '™', '´', '¨', '≠', 'Æ', 'Ø',
	'∞', '±', '≤', '≥', '¥', 'µ', '∂', '∑', '∏', 'π', '∫', 'ª', 'º', 'Ω', 'æ', 'ø',
	'¿', '¡', '¬', '√', 'ƒ', '≈', '∆', '«', '»', '…', ' ', 'À', 'Ã', 'Õ', 'Œ', 'œ',
	'–', '—', '“', '”', '‘', '’', '÷', '◊', 'ÿ', 'Ÿ', '⁄', '€', '‹', '›', 'ﬁ', 'ﬂ',
	'‡', '·', '‚', '„', '‰', 'Â', 'Ê', 'Á', 'Ë', 'È', 'Í', 'Î', 'Ï', 'Ì', 'Ó', 'Ô',
	'', 'Ò', 'Ú', 'Û', 'Ù', 'ı', 'ˆ', '˜', '¯', '˘', '˙', '˚', '¸', '˝', '˛', 'ˇ',
}
