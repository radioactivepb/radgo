package dwg

// appVersion is the application version in the file header (§4.1 p. 22) and
// the version numbers of the auxiliary header (§27 p. 259): AC1018.
// AutoCAD 2004 writes it into R2000 files too (PROVENANCE.md, "Observed").
// Later versions have their own, see application.
const appVersion = 25

// application returns the version of the application (§27 p. 259) and its
// maintenance version: of the AutoCAD that the version of the file is named
// after (PROVENANCE.md).
func (b *builder) application() (version, maintenance byte) {
	switch b.ver {
	case r2007:
		return 27, 1
	case r2010:
		return 29, 6
	case r2013:
		return 31, 8
	case r2018:
		return 33, 0
	}
	return appVersion, 0
}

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
	secs := []*section{ // §4.5 p. 29, in this order
		{name: secFileDepList, data: make([]byte, 8), pageSize: 0x80, stored: true, unknown: true}, // no features, no files (§17 p. 95)
		{name: secPreview, data: previewArea(), pageSize: 0x400, stored: true},
		{name: secSummaryInfo, data: b.summaryInfo(), pageSize: 0x80, stored: true},
		{name: secRevHistory, data: b.revHistory(), pageSize: pageSize},
		{name: secObjects, data: objects, pageSize: pageSize},
		{name: secFreeSpace, data: b.freeSpace(), pageSize: pageSize},
		{name: secTemplate, data: tmpl, pageSize: pageSize},
		{name: secHandles, data: encodeObjectMap(locs), pageSize: pageSize},
		// Eight unknown bytes follow the classes (§10.1 p. 84).
		{name: secClasses, data: append(classes, make([]byte, 8)...), pageSize: pageSize},
		{name: secAuxHeader, data: b.auxHeader(), pageSize: pageSize},
		{name: secHeader, data: header, pageSize: pageSize},
	}
	switch {
	case b.ver == r2007:
		return b.writeContainer2007(secs[1:])
	case b.ver > r2007:
		// The later versions of AutoCAD leave out an empty file dependency
		// list (PROVENANCE.md).
		secs = secs[1:]
	}
	out, err := writeContainer(secs)
	if err == nil && b.ver > r2007 {
		b.versionBytes(out)
	}
	return out, err
}

// versionBytes sets the bytes of the file header that depend on the version,
// from R2007 on (§5.2 p. 36, §6 p. 67).
func (b *builder) versionBytes(h []byte) {
	app, maint := b.application()
	copy(h, b.ver)
	h[0x0B] = b.maintenance()
	h[0x11], h[0x12] = app, maint
	if b.ver < r2018 { // the same again (PROVENANCE.md)
		h[0x16], h[0x17] = app, maint
	}
}

// fileDate is TDCREATE and TDUPDATE as raw longs.
func fileDate(p []byte) []byte { return binaryLE32(binaryLE32(p, julianDay), 0) }

// noString is an empty string of the summary information (§13 p. 88) and the
// template: a 16-bit length that counts the zero at the end, then the zero,
// two bytes from R2007 on.
func (b *builder) noString() []byte {
	if b.ver >= r2007 {
		return []byte{1, 0, 0, 0}
	}
	return []byte{1, 0, 0}
}

// summaryInfo encodes the summary information (§13 pp. 88-89), all empty.
func (b *builder) summaryInfo() []byte {
	var p []byte
	for i := 0; i < 8; i++ { // title to hyperlink base
		p = append(p, b.noString()...)
	}
	p = append(p, make([]byte, 8)...) // editing time
	p = fileDate(fileDate(p))
	return append(p, make([]byte, 2+4+4)...) // no properties, two unknown longs
}

// revHistory encodes the revision history (§18.1 p. 97) of a file without
// one. From R2007 on AutoCAD writes four longs (PROVENANCE.md).
func (b *builder) revHistory() []byte {
	p := make([]byte, 12)
	if b.ver >= r2007 {
		p = make([]byte, 16)
		p[8] = 1
	}
	return p
}

// freeSpace encodes the ObjFreeSpace section (§21.1 p. 241). The offset of
// the objects is 0, as AutoCAD writes it. From R2010 on its numbers are
// twice as wide and the offset is gone (PROVENANCE.md).
func (b *builder) freeSpace() []byte {
	wide := b.ver >= r2010
	number := func(p []byte, v uint32) []byte {
		if p = binaryLE32(p, v); wide {
			p = binaryLE32(p, 0)
		}
		return p
	}
	p := number(nil, 0)
	p = number(p, uint32(len(b.objs)))
	p = fileDate(p)
	if !wide {
		p = binaryLE32(p, 0) // offset of the objects
	}
	p = append(p, 4) // four 64-bit values
	for _, v := range []uint32{0x32, 0x64, 0x200, 0xFFFFFFFF} {
		p = number(number(p, v), 0)
	}
	return p
}

// auxHeader encodes the auxiliary header (§27 pp. 259-260) of a file saved
// once. It has the 123 bytes that AutoCAD gives it. R2018 has the
// maintenance versions as longs, which makes 129 (PROVENANCE.md).
func (b *builder) auxHeader() []byte {
	app, maint := b.application()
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
	version := func() {
		rs(uint16(app), uint16(maint))
		if b.ver >= r2018 {
			rs(0)
		}
	}
	version()
	rl(1, 0xFFFFFFFF) // saves, -1
	rs(1, 0)          // saves, in two parts
	rl(0)
	version()
	version()
	if b.ver < r2018 {
		// Of Windows, it seems: 6.2 and 9200 (PROVENANCE.md). AutoCAD 2018 and
		// later leave them out.
		rs(0x206, 0x23F0, 0x206, 0x23F0)
	} else {
		rs(0, 0, 0, 0)
	}
	rs(0, 1)
	rl(0, 0, 0, 0, 0)
	p = fileDate(fileDate(p))
	seed := uint32(0xFFFFFFFF)
	if handseed := b.next + 1; handseed < 0x7FFFFFFF {
		seed = uint32(handseed)
	}
	rl(seed, 0) // HANDSEED, no educational stamp
	rs(0, 1)    // saves, part 1 less part 2
	rl(0, 0, 0, 1, 0, 0, 0, 0)
	return p
}
