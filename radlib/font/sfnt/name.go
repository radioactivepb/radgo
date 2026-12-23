package sfnt

import (
	"slices"
	"strings"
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
		score, mac := nameScore(pid, eid, lang)
		if score == 0 {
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

// nameScore ranks a name record by the order Name documents: 0 for a
// record Name never uses, 4 for the best possible. mac reports a Mac
// Roman record.
func nameScore(pid, eid, lang uint16) (score int, mac bool) {
	switch {
	case pid == 3 && (eid == 0 || eid == 1 || eid == 10), pid == 0:
		// Windows symbol fonts (encoding 0) name themselves in
		// UTF-16 too, as HarfBuzz and fontconfig read them.
		if pid == 3 && lang == 0x409 || pid == 0 {
			return 4, false
		}
		return 2, false
	case pid == 1 && eid == 0:
		if lang == 0 {
			return 3, true
		}
		return 1, true
	}
	return 0, false
}

// namesCapped returns the strings Name would return for each ID in want,
// each cut to at most maxRunes characters, from one pass over the name
// table. Its cost is the record count plus maxRunes per ID, however many
// IDs alias one long string.
func (f *Font) namesCapped(want map[NameID]string, maxRunes int) {
	type pick struct {
		raw   data
		score int
		mac   bool
	}
	n := f.tables[tag("name")]
	count := int(n.u16(2))
	strs := n.from(int(n.u16(4)))
	best := make(map[NameID]pick, len(want))
	for i := 0; i < count; i++ {
		r := 6 + 12*i
		if r+12 > len(n) {
			break // the records past the table's end read as ID 0 and are absent
		}
		nid := NameID(n.u16(r + 6))
		if _, ok := want[nid]; !ok {
			continue
		}
		score, mac := nameScore(n.u16(r), n.u16(r+2), n.u16(r+4))
		if score <= best[nid].score {
			continue
		}
		raw := strs.slice(int(n.u16(r+10)), int(n.u16(r+8)))
		if raw == nil {
			continue
		}
		best[nid] = pick{raw, score, mac}
	}
	for id, p := range best {
		if p.mac {
			want[id] = macRoman(p.raw[:min(len(p.raw), maxRunes)])
			continue
		}
		u := p.raw[:min(len(p.raw), 2*maxRunes)]
		if len(u) >= 2 && len(u) < len(p.raw) && utf16.IsSurrogate(rune(u.u16(len(u)-2))) {
			u = u[:len(u)-2] // do not split a surrogate pair
		}
		want[id] = utf16BE(u)
	}
}

// Limits of otherFamilies, far above what fonts have (CJK fonts name
// their family in a handful of languages), so that a hostile name table
// costs little time and leaves little to keep.
const (
	maxFamilyRecords = 256  // family name records decoded
	maxFamilyRecord  = 256  // bytes of one record; a longer one is skipped
	maxFamilyBytes   = 1024 // bytes of all the names returned
)

// otherFamilies returns the family names in the name table, of IDs 1 and
// 16 in every language Name can decode, but for primary, blank ones and
// repeats, in the table's order.
func (f *Font) otherFamilies(primary string) []string {
	n := f.tables[tag("name")]
	count := int(n.u16(2))
	strs := n.from(int(n.u16(4)))
	var out []string
	decoded, size := 0, 0
	for i := 0; i < count && decoded < maxFamilyRecords; i++ {
		r := 6 + 12*i
		if r+12 > len(n) {
			break
		}
		if nid := NameID(n.u16(r + 6)); nid != NameFamily && nid != NameTypographicFamily {
			continue
		}
		score, mac := nameScore(n.u16(r), n.u16(r+2), n.u16(r+4))
		length := int(n.u16(r + 8))
		if score == 0 || length > maxFamilyRecord {
			continue
		}
		raw := strs.slice(int(n.u16(r+10)), length)
		if raw == nil {
			continue
		}
		decoded++
		var s string
		if mac {
			s = macRoman(raw)
		} else {
			s = utf16BE(raw)
		}
		if strings.TrimSpace(s) == "" || strings.ContainsRune(s, 0) || strings.EqualFold(s, primary) ||
			size+len(s) > maxFamilyBytes || slices.Contains(out, s) {
			continue
		}
		size += len(s)
		out = append(out, s)
	}
	return out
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
