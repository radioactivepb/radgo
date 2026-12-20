package dwg

import "testing"

// Entries of the table printed in ODA spec §2.14.1 pp. 15-16.
func TestCRCTableSpec(t *testing.T) {
	for i, want := range map[int]uint16{
		0: 0x0000, 1: 0xC0C1, 2: 0xC181, 3: 0x0140, 7: 0xC241,
		8: 0xC601, 16: 0xCC01, 63: 0x1040, 64: 0xF001, 128: 0xA001,
		200: 0x9601, 254: 0x8081, 255: 0x4040,
	} {
		if crcTable[i] != want {
			t.Errorf("crcTable[%d] = %#04x, want %#04x", i, crcTable[i], want)
		}
	}
}

// The R14 file header dump in ODA spec §9 pp. 80-81 (empty14.dwg): the
// CRC over bytes 0x00-0x45 with seed 0, XORed with 0x3CC4 for five
// section locators (§3.2.6 p. 20), is stored at 0x46 as 2D 5C.
func TestFileHeaderCRCSpecDump(t *testing.T) {
	hdr := mustHex("414331303134000000000000013f0c000000001e00050000000058000000ed01000001450200002600000002270b00005000000003770b000035000000043b0c0000040000002d5c")
	got := crc8(0, hdr[:0x46]) ^ crcXor5
	if got != uint16(hdr[0x46])|uint16(hdr[0x47])<<8 {
		t.Fatalf("crc = %#04x", got)
	}
}

// R14 object examples in ODA spec §20.4: each object's CRC covers its
// size bytes and data, seeded with 0xC0C1, stored little-endian.
func TestObjectCRCSpecExamples(t *testing.T) {
	for _, c := range []struct {
		name, data string
		crc        uint16
	}{
		{"VERTEX 2D, p. 115", "220042805366F80000015B000000000000000008000000000000000205550060A21E80C1", 0xFCB2},
		{"CIRCLE, p. 120", "2B00448064A0C80800055B0A88A1BF903FC34800452DC2C76F28FA046A9DCD75A21A729FD4982887E09650866D", 0x1C36},
		{"LAYER, p. 162", "1B004CC0666A2000000909444546504F494E5453C041D0408C14144548", 0x8F34},
	} {
		if got := crc8(crcSeedSection, mustHex(c.data)); got != c.crc {
			t.Errorf("%s: crc %#04x, want %#04x", c.name, got, c.crc)
		}
	}
}
