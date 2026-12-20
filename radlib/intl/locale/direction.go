package locale

import "strings"

// rtlScripts are the scripts written right to left (ICU 78
// uscript_isRightToLeft).
const rtlScripts = " Arab Hebr Syrc Thaa Cprt Khar Hung Mand Mero Nkoo Orkh Phnx Lydi Armi Avst Mani Phli Phlp Prti Samr Sarb Mend Merc Narb Nbat Palm Hatr Adlm Rohg Sogd Sogo Elym Chrs Yezi Ougr Gara Sidt "

// IsRightToLeft reports whether text in the locale runs right to left,
// from its script or its language's likely script, as ECMA-402
// Intl.Locale.prototype.getTextInfo().direction says. User interfaces
// mirror their layout for such locales.
func (t Tag) IsRightToLeft() bool {
	script := t.Script
	if script == "" {
		if m, err := t.Maximize(); err == nil {
			script = m.Script
		}
	}
	return len(script) == 4 && strings.Contains(rtlScripts, " "+script+" ")
}
