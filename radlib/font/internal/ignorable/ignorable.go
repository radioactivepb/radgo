// Package ignorable tells which code points are default ignorable: those
// that are not drawn, such as joiners, variation selectors, bidi marks
// and the soft hyphen. font/shape hides them and font/sysfont does not
// look for a font that has them.
package ignorable

// Default reports whether r is default ignorable. It follows HarfBuzz,
// whose set is Unicode's Default_Ignorable_Code_Point without U+115F,
// U+1160, U+3164, U+FFA0 and U+1BCA0..1BCA3, so that fonts can draw
// them.
func Default(r rune) bool {
	plane := r >> 16
	if plane == 0 {
		switch r >> 8 {
		case 0x00:
			return r == 0x00AD
		case 0x03:
			return r == 0x034F
		case 0x06:
			return r == 0x061C
		case 0x17:
			return r >= 0x17B4 && r <= 0x17B5
		case 0x18:
			return r >= 0x180B && r <= 0x180F
		case 0x20:
			return (r >= 0x200B && r <= 0x200F) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2060 && r <= 0x206F)
		case 0xFE:
			return (r >= 0xFE00 && r <= 0xFE0F) || r == 0xFEFF
		case 0xFF:
			return r >= 0xFFF0 && r <= 0xFFF8
		}
		return false
	}
	switch plane {
	case 0x01:
		return r >= 0x1D173 && r <= 0x1D17A
	case 0x0E:
		return r >= 0xE0000 && r <= 0xE0FFF
	}
	return false
}
