package dwg

// crcTable is the 256-entry table of §2.14.1 (pp. 15-16). The printed
// table is the reflected CRC-16 with polynomial 0xA001; it is generated
// here and checked against entries of the printed table in crc_test.go.
var crcTable = func() (t [256]uint16) {
	for i := range t {
		c := uint16(i)
		for k := 0; k < 8; k++ {
			if c&1 != 0 {
				c = c>>1 ^ 0xA001
			} else {
				c >>= 1
			}
		}
		t[i] = c
	}
	return
}()

// crc8 is the spec's "8-bit CRC" function (§2.14.1 p. 16), which
// returns a 16-bit value: it continues the CRC dx over p.
func crc8(dx uint16, p []byte) uint16 {
	for _, c := range p {
		al := c ^ byte(dx)
		dx = dx>>8 ^ crcTable[al]
	}
	return dx
}

// CRC seeds and XOR values.
const (
	// crcSeedSection seeds the header variables section CRC (§9 p. 80)
	// and, as the R14 examples in §20.4 show, each object's CRC.
	crcSeedSection = 0xC0C1
	// crcXor5 is XORed into the file header CRC when there are five
	// section-locator records (§3.2.6 p. 20).
	crcXor5 = 0x3CC4
)
