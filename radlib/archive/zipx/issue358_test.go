package zipx

import (
	"archive/zip"
	"bytes"
	"testing"
	"time"
)

// TestIssue358EncryptedNameUTF8Flag: an entry with a non-ASCII name must
// carry the "language encoding" flag (bit 11), or other tools read the
// name as CP437. CreateHeader sets it (through zip.Writer.CreateHeader);
// CreateEncrypted goes through CreateRaw, which does not.
func TestIssue358EncryptedNameUTF8Flag(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	pw, err := CreateHeader(w, &zip.FileHeader{Name: "plain-é.txt", Method: zip.Deflate})
	if err != nil {
		t.Fatal(err)
	}
	pw.Write([]byte("x"))
	ew, err := CreateEncrypted(w, &zip.FileHeader{Name: "secret-é.txt", Method: zip.Deflate}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	ew.Write([]byte("x"))
	if err := ew.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.File {
		if f.Flags&0x800 == 0 || f.NonUTF8 {
			t.Errorf("%q: flags %#x, NonUTF8 %v: the UTF-8 name flag is not set", f.Name, f.Flags, f.NonUTF8)
		}
	}
}

// TestIssue358EncryptedModTime: the same cause loses FileHeader.Modified,
// which only zip.Writer.CreateHeader turns into the stored date fields.
func TestIssue358EncryptedModTime(t *testing.T) {
	when := time.Date(2026, 12, 17, 10, 30, 0, 0, time.UTC)
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	ew, err := CreateEncrypted(w, &zip.FileHeader{Name: "a.txt", Method: zip.Store, Modified: when}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	ew.Write([]byte("x"))
	ew.Close()
	w.Close()
	r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.File[0].Modified; !got.Equal(when) {
		t.Errorf("Modified read back as %v, want %v", got, when)
	}
}
