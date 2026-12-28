package xlsx

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"strings"
	"sync"
	"testing"
)

// totalPart is a part of a test file. stated is the size the file gives for
// it, or 0 for the true one.
type totalPart struct {
	name, data string
	stated     uint64
}

func totalZip(t *testing.T, parts []totalPart) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for _, p := range parts {
		var c bytes.Buffer
		fw, _ := flate.NewWriter(&c, flate.BestCompression)
		fw.Write([]byte(p.data))
		fw.Close()
		h := &zip.FileHeader{Name: p.name, Method: zip.Deflate, CRC32: crc32.ChecksumIEEE([]byte(p.data)),
			CompressedSize64: uint64(c.Len()), UncompressedSize64: uint64(len(p.data))}
		if p.stated != 0 {
			h.UncompressedSize64 = p.stated
		}
		w, err := z.CreateRaw(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(c.Bytes())
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// totalSize is what the parts decompress to.
func totalSize(parts []totalPart) (n int64) {
	for _, p := range parts {
		n += int64(len(p.data))
	}
	return n
}

// totalBook has n sheets with a row and a picture of 1000 bytes
// each, as Writer makes them.
func totalBook(t *testing.T, n int) []totalPart {
	t.Helper()
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	for i := range n {
		s, err := w.NewSheet(fmt.Sprintf("s%d", i))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.WriteRow("text", i); err != nil {
			t.Fatal(err)
		}
		var pic bytes.Buffer
		if err := png.Encode(&pic, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
			t.Fatal(err)
		}
		data := fmt.Appendf(pic.Bytes(), "%0*d", 1000-pic.Len(), i)
		if err := s.AddImage(Image{Data: data, ContentType: "image/png", Anchor: Anchor{Width: 10, Height: 10}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var parts []totalPart
	for _, f := range z.File {
		if strings.HasPrefix(f.Name, "docProps/") {
			continue // not read
		}
		rc, _ := f.Open()
		data, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, totalPart{name: f.Name, data: string(data)})
	}
	return parts
}

// totalReadBook reads everything in a workbook, and returns the first error.
func totalReadBook(data []byte, opt *Options) error {
	wb, err := Open(bytes.NewReader(data), int64(len(data)), opt)
	if err != nil {
		return err
	}
	for _, s := range wb.Sheets {
		if _, err := s.ReadAll(); err != nil {
			return err
		}
		if _, err := s.Images(); err != nil {
			return err
		}
	}
	return nil
}

func TestMaxTotalSize(t *testing.T) {
	parts := totalBook(t, 20)
	data, size := totalZip(t, parts), totalSize(parts)
	for _, tt := range []struct {
		opt  Options
		fail bool
	}{
		{Options{}, false},
		{Options{MaxTotalSize: -1}, false},
		{Options{MaxTotalSize: size}, false},
		{Options{MaxTotalSize: size, MaxPartSize: -1}, false},
		{Options{MaxTotalSize: size - 1}, true},
		{Options{MaxTotalSize: size - 1, MaxPartSize: -1}, true},
		{Options{MaxTotalSize: size - 1, MaxPartSize: 20000}, true},
		{Options{MaxTotalSize: size - 20000, NoImages: true}, false},
		{Options{MaxTotalSize: size - 20001, NoImages: true}, true},
	} {
		err := totalReadBook(data, &tt.opt)
		if errors.Is(err, ErrTooLarge) != tt.fail || err != nil != tt.fail {
			t.Errorf("%+v: %v, want failure %v", tt.opt, err, tt.fail)
		}
		if tt.fail && !strings.Contains(err.Error(), "MaxTotalSize") {
			t.Errorf("%+v: %v does not name MaxTotalSize", tt.opt, err)
		}
	}
	// Wherever the limit falls, reading fails: no part goes missing.
	for n := int64(1); n < size; n += 97 {
		if err := totalReadBook(data, &Options{MaxTotalSize: n}); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("MaxTotalSize %d of %d: %v", n, size, err)
		}
	}
	// From Open the error matches ErrFormat too, as for MaxPartSize.
	if _, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxTotalSize: 100}); !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrFormat) {
		t.Errorf("Open: %v, want ErrTooLarge and ErrFormat", err)
	}
}

// What is read again does not count again, also by several goroutines.
func TestMaxTotalSizeAgain(t *testing.T) {
	parts := totalBook(t, 5)
	data := totalZip(t, parts)
	wb, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxTotalSize: totalSize(parts)})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, s := range wb.Sheets {
				if _, err := s.ReadAll(); err != nil {
					t.Error(err)
				}
				if _, err := s.Images(); err != nil {
					t.Error(err)
				}
				if _, err := s.ConditionalFormats(); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
}

// The sizes the file states don't count.
func TestMaxTotalSizeStated(t *testing.T) {
	for _, stated := range []uint64{1, 100 << 20} {
		parts := totalBook(t, 2)
		for i := range parts {
			if parts[i].name == "xl/worksheets/sheet2.xml" {
				parts[i].stated = stated
			}
		}
		data := totalZip(t, parts)
		wb, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxTotalSize: totalSize(parts)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wb.Sheets[0].ReadAll(); err != nil {
			t.Errorf("stated %d: %v", stated, err)
		}
		// The false size makes the sheet unreadable, but not too large.
		if _, err := wb.Sheets[1].ReadAll(); !errors.Is(err, ErrFormat) || errors.Is(err, ErrTooLarge) {
			t.Errorf("stated %d: %v, want only ErrFormat", stated, err)
		}
	}
}
