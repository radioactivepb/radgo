package dwg

// appVersion is the application version in the file header (§4.1 p. 22) and
// the version numbers of the auxiliary header (§27 p. 259): AC1018.
// AutoCAD 2004 writes it into R2000 files too (PROVENANCE.md, "Observed").
const appVersion = 25

// The version of the application's DWG code (§10.2 p. 85), which AutoCAD 2004
// writes with each class (PROVENANCE.md, "Observed").
const (
	classDwgVersion  = 22
	classMaintenance = 42
)

// assembleR2004 puts the sections into an R2004 file (§4). The sections
// that the spec calls optional and that say nothing here, AppInfo,
// VBAProject and Security, are left out.
func (b *builder) assembleR2004(header, classes, tmpl []byte) ([]byte, error) {
	// The objects follow one long, 0x0DCA (§20 p. 100), and the object map
	// counts from the start of the section (§23.2 p. 243).
	objects := binaryLE32(nil, 0x0DCA)
	locs, size, err := b.placeObjects(len(objects))
	if err != nil {
		return nil, err
	}
	objects = append(make([]byte, 0, size), objects...)
	for _, o := range b.objs {
		objects = append(objects, o.data...)
	}
	out, err := writeContainer([]*section{ // §4.5 p. 29, in this order
		{name: secFileDepList, data: make([]byte, 8), pageSize: 0x80, stored: true, unknown: true}, // no features, no files (§17 p. 95)
		{name: secPreview, data: previewArea(), pageSize: 0x400, stored: true},
		{name: secSummaryInfo, data: summaryInfo(), pageSize: 0x80, stored: true},
		{name: secRevHistory, data: make([]byte, 12), pageSize: pageSize}, // §18.1 p. 97
		{name: secObjects, data: objects, pageSize: pageSize},
		{name: secFreeSpace, data: freeSpace(len(b.objs)), pageSize: pageSize},
		{name: secTemplate, data: tmpl, pageSize: pageSize},
		{name: secHandles, data: encodeObjectMap(locs), pageSize: pageSize},
		// Eight unknown bytes follow the classes (§10.1 p. 84).
		{name: secClasses, data: append(classes, make([]byte, 8)...), pageSize: pageSize},
		{name: secAuxHeader, data: auxHeader(b.next + 1), pageSize: pageSize},
		{name: secHeader, data: header, pageSize: pageSize},
	})
	if err == nil && b.ver >= r2007 {
		copy(out, b.ver)
		out[0x0B] = b.maintenance()
	}
	return out, err
}

// fileDate is TDCREATE and TDUPDATE as raw longs.
func fileDate(p []byte) []byte { return binaryLE32(binaryLE32(p, julianDay), 0) }

// appString encodes a string of the summary information (§13 p. 88): a 16-bit
// length that counts the zero at the end, then the bytes and the zero.
func appString(s string) []byte {
	n := len(s) + 1
	return append(append([]byte{byte(n), byte(n >> 8)}, s...), 0)
}

// summaryInfo encodes the summary information (§13 pp. 88-89), all empty.
func summaryInfo() []byte {
	var p []byte
	for i := 0; i < 8; i++ { // title to hyperlink base
		p = append(p, appString("")...)
	}
	p = append(p, make([]byte, 8)...) // editing time
	p = fileDate(fileDate(p))
	return append(p, make([]byte, 2+4+4)...) // no properties, two unknown longs
}

// freeSpace encodes the ObjFreeSpace section (§21.1 p. 241) of a file with
// n objects. The offset of the objects is 0, as AutoCAD writes it.
func freeSpace(n int) []byte {
	p := binaryLE32(nil, 0)
	p = binaryLE32(p, uint32(n))
	p = fileDate(p)
	p = binaryLE32(p, 0) // offset of the objects
	p = append(p, 4)     // four 64-bit values
	for _, v := range []uint32{0x32, 0x64, 0x200, 0xFFFFFFFF} {
		p = binaryLE32(binaryLE32(p, v), 0)
	}
	return p
}

// auxHeader encodes the auxiliary header (§27 pp. 259-260) of a file saved
// once. Its 123 bytes are the size AutoCAD 2004 gives it. So are the two pairs
// of numbers where the spec has 5 and 0x893.
func auxHeader(handseed uint64) []byte {
	p := []byte{0xFF, 0x77, 0x01}
	rs := func(vs ...uint16) {
		for _, v := range vs {
			p = append(p, byte(v), byte(v>>8))
		}
	}
	rl := func(vs ...uint32) {
		for _, v := range vs {
			p = binaryLE32(p, v)
		}
	}
	rs(appVersion, 0)
	rl(1, 0xFFFFFFFF) // saves, -1
	rs(1, 0)          // saves, in two parts
	rl(0)
	rs(appVersion, 0, appVersion, 0, 0x206, 0x23F0, 0x206, 0x23F0, 0, 1)
	rl(0, 0, 0, 0, 0)
	p = fileDate(fileDate(p))
	seed := uint32(0xFFFFFFFF)
	if handseed < 0x7FFFFFFF {
		seed = uint32(handseed)
	}
	rl(seed, 0) // HANDSEED, no educational stamp
	rs(0, 1)    // saves, part 1 less part 2
	rl(0, 0, 0, 1, 0, 0, 0, 0)
	return p
}
