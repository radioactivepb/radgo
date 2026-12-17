package meta

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"runtime"
	"testing"
)

// allocated returns the bytes f allocates.
func allocated(f func()) uint64 {
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	f()
	runtime.ReadMemStats(&m1)
	return m1.TotalAlloc - m0.TotalAlloc
}

// jpegExtXMP appends an extended-XMP APP1 segment to f.
func jpegExtXMP(f *bytes.Buffer, guid string, full, off uint32, chunk []byte) {
	p := []byte(sigXMPExt)
	p = append(p, guid...)
	p = binary.BigEndian.AppendUint32(p, full)
	p = binary.BigEndian.AppendUint32(p, off)
	p = append(p, chunk...)
	f.Write([]byte{0xFF, 0xE1, byte((len(p) + 2) >> 8), byte(len(p) + 2)})
	f.Write(p)
}

// Issue #382: every extended-XMP segment with a new GUID made readJPEG
// allocate the full length it declares (up to 64 MiB): 79 bytes of file
// per 64 MiB. Only the GUID the main packet names is assembled now.
func TestJPEGExtendedXMPDeclaredLength(t *testing.T) {
	var f bytes.Buffer
	f.Write([]byte{0xFF, 0xD8})
	for i := 0; i < 16; i++ {
		jpegExtXMP(&f, fmt.Sprintf("%032d", i), 1<<26, 0, nil)
	}
	f.Write([]byte{0xFF, 0xD9})
	var err error
	if n := allocated(func() { _, err = ReadBytes(f.Bytes()) }); err != nil || n > 1<<20 {
		t.Fatalf("ReadBytes of a %d-byte JPEG: %v, allocated %d bytes", f.Len(), err, n)
	}
}

// The extension the main packet names is assembled from its chunks, in
// any order; other GUIDs and an incomplete extension are ignored.
func TestJPEGExtendedXMPAssembled(t *testing.T) {
	const guid = "0123456789ABCDEF0123456789ABCDEF"
	main := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:xmpNote="http://ns.adobe.com/xmp/note/" xmpNote:HasExtendedXMP="` + guid + `"/></rdf:RDF></x:xmpmeta>`
	build := func(chunks ...string) []byte {
		var f bytes.Buffer
		f.Write([]byte{0xFF, 0xD8})
		p := append([]byte(sigXMP), main...)
		f.Write([]byte{0xFF, 0xE1, byte((len(p) + 2) >> 8), byte(len(p) + 2)})
		f.Write(p)
		jpegExtXMP(&f, "FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF", 10, 0, []byte("0123456789"))
		offs := make([]uint32, len(chunks)+1)
		for i, c := range chunks {
			offs[i+1] = offs[i] + uint32(len(c))
		}
		for i := len(chunks) - 1; i >= 0; i-- { // last chunk first
			jpegExtXMP(&f, guid, 12, offs[i], []byte(chunks[i]))
		}
		f.Write([]byte{0xFF, 0xD9})
		return f.Bytes()
	}
	m, err := ReadBytes(build("hello ", "world!"))
	if err != nil || string(m.XMPExtension) != "hello world!" {
		t.Fatalf("XMPExtension %q, %v; want %q", m.XMPExtension, err, "hello world!")
	}
	if m, err := ReadBytes(build("hello ")); err != nil || m.XMPExtension != nil {
		t.Fatalf("incomplete extension: XMPExtension %q, %v; want none", m.XMPExtension, err)
	}
}

// heifBox builds an ISO BMFF box.
func heifBox(typ string, payload ...[]byte) []byte {
	b := make([]byte, 8)
	copy(b[4:], typ)
	for _, p := range payload {
		b = append(b, p...)
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return b
}

// heifExifItems builds a HEIF file with n "Exif" items, each a single
// to-the-end-of-file extent whose first four bytes (the TIFF header
// offset) are FF FF FF FF, so none is accepted and every one is copied.
func heifExifItems(n int) []byte {
	be := binary.BigEndian
	var infes, locs []byte
	for i := 0; i < n; i++ {
		e := []byte{2, 0, 0, 0}
		e = be.AppendUint16(e, uint16(i+1))
		e = append(e, 0, 0)
		e = append(e, "Exif"...)
		e = append(e, 0)
		infes = append(infes, heifBox("infe", e)...)
		locs = be.AppendUint16(locs, uint16(i+1)) // item id
		locs = append(locs, 0, 0)                 // data reference
		locs = append(locs, 0, 1)                 // one extent
		locs = append(locs, 0, 0, 0, 20)          // offset 20: the "free" payload
	}
	iinf := heifBox("iinf", []byte{0, 0, 0, 0}, be.AppendUint16(nil, uint16(n)), infes)
	iloc := heifBox("iloc", []byte{0, 0, 0, 0, 0x40, 0x00}, be.AppendUint16(nil, uint16(n)), locs)
	out := heifBox("ftyp", []byte("heic"))                            // 12 bytes
	out = append(out, heifBox("free", []byte{255, 255, 255, 255})...) // payload at 20
	return append(out, heifBox("meta", []byte{0, 0, 0, 0}, iinf, iloc)...)
}

// Issue #391: readHEIF copied the whole item for every Exif item it then
// rejected on its first four bytes: n items x file size.
func TestHEIFRejectedExifNotCopied(t *testing.T) {
	b := heifExifItems(16000) // 496 KB; the old code copied 8 GB
	var m *Metadata
	var err error
	if n := allocated(func() { m, err = ReadBytes(b) }); err != nil || m.EXIF != nil || n > 16<<20 {
		t.Fatalf("ReadBytes of a %d-byte file: %v, exif=%v, allocated %d bytes", len(b), err, m != nil && m.EXIF != nil, n)
	}
}

// Issue #398: xmp:Rating="NaN" gave a Rating of MinInt64 on amd64.
func TestRatingNaN(t *testing.T) {
	var zero float64
	if r := clampRating(zero / zero); r != 0 {
		t.Fatalf("clampRating(NaN) = %d, want 0", r)
	}
}
