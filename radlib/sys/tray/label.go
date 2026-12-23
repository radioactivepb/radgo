package tray

import "strings"

// plainLabel turns the portable "_Open" mnemonic markup into plain text for
// backends without mnemonics (macOS): "__" is a literal underscore and a
// single "_" is a mnemonic marker that is dropped. It builds on every
// platform so it can be tested on Linux.
func plainLabel(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '_' {
			b.WriteByte(s[i])
		} else if i+1 < len(s) && s[i+1] == '_' {
			b.WriteByte('_')
			i++
		}
	}
	return b.String()
}
