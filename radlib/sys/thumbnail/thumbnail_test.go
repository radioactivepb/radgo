package thumbnail

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// TestMain points XDG_CACHE_HOME at a temporary folder, so that nothing
// here can reach the user's real thumbnail cache even by mistake.
func TestMain(m *testing.M) {
	tmp, err := os.MkdirTemp("", "thumbnail-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_CACHE_HOME", tmp)
	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}

func thumbCache(t *testing.T, app string) *Cache {
	t.Helper()
	c, err := New(&Options{Dir: t.TempDir(), App: app})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func thumbImage(w, h int, c color.Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	return img
}

func thumbSource() Source {
	return Source{URI: "file:///home/me/a%20b.jpg", MTime: time.Unix(1700000000, 0), Size: 1234, MIME: "image/jpeg"}
}

func TestThumbnailName(t *testing.T) {
	// The example in the Thumbnail Managing Standard.
	if got := Name("file:///home/jens/photos/me.png"); got != "c6ee772d9e49320e97ec29a7eb5b1697.png" {
		t.Errorf("Name = %s", got)
	}
}

func TestThumbnailFileURI(t *testing.T) {
	for _, tc := range []struct {
		path string
		win  bool
		want string
	}{
		{"/home/me/photo.jpg", false, "file:///home/me/photo.jpg"},
		// GLib keeps ! ' ( ) * and escapes ; # % space and non-ASCII.
		{"/home/me/a b(1)!*';#%é?.jpg", false, "file:///home/me/a%20b(1)!*'%3B%23%25%C3%A9%3F.jpg"},
		{"/x/&=:@+$,~-_.", false, "file:///x/&=:@+$,~-_."},
		{"/x/[a]{b}|\\^`\"<>", false, "file:///x/%5Ba%5D%7Bb%7D%7C%5C%5E%60%22%3C%3E"},
		{`C:\Users\me\x y.png`, true, "file:///C:/Users/me/x%20y.png"},
		{`\\server\share\f.png`, true, "file://server/share/f.png"},
		// The host keeps ' but, unlike the path, escapes & = + $ ,.
		{`\\se rv'er&=+$,\a&b\f.png`, true, "file://se%20rv'er%26%3D%2B%24%2C/a&b/f.png"},
	} {
		if got := fileURI(tc.path, tc.win); got != tc.want {
			t.Errorf("fileURI(%q, %v) = %q, want %q", tc.path, tc.win, got, tc.want)
		}
	}
	if runtime.GOOS != "windows" {
		u, err := FileURI("/a/./b/../c d")
		if err != nil || u != "file:///a/c%20d" {
			t.Errorf("FileURI = %q, %v", u, err)
		}
	}
}

func TestThumbnailDefaultDir(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	// Each goos takes its own kind of absolute home, whatever the host.
	homes := map[string]string{"darwin": "/Users/me", "windows": `C:\Users\me`}
	c, err := newCache(nil, dirs.New("linux", env(map[string]string{"XDG_CACHE_HOME": "/tmp/xc"}), "/home/me", nil, 1000), "linux")
	if err != nil || filepath.ToSlash(c.Dir()) != "/tmp/xc/thumbnails" {
		t.Errorf("linux: %v, %v", c, err)
	}
	if _, err := newCache(nil, dirs.New("linux", nil, "", nil, 1000), "linux"); !errors.Is(err, ErrNoCache) {
		t.Errorf("no home: %v", err)
	}
	for _, goos := range []string{"darwin", "windows"} {
		if _, err := newCache(nil, dirs.New(goos, nil, homes[goos], nil, 1000), goos); !errors.Is(err, ErrNoApp) {
			t.Errorf("%s without App: %v", goos, err)
		}
	}
	c, err = newCache(&Options{App: "viewer"}, dirs.New("darwin", nil, homes["darwin"], nil, 1000), "darwin")
	if err != nil || !strings.HasSuffix(filepath.ToSlash(c.Dir()), "/Library/Caches/viewer/thumbnails") {
		t.Errorf("darwin: %v, %v", c, err)
	}
	for _, app := range []string{"a/b", "..", `a\b`} {
		if _, err := New(&Options{Dir: t.TempDir(), App: app}); err == nil {
			t.Errorf("App %q accepted", app)
		}
	}
}

func TestThumbnailSaveLoad(t *testing.T) {
	c := thumbCache(t, "test-1.0")
	src := thumbSource()
	if _, err := c.Load(src, Normal); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Load before Save: %v", err)
	}
	if err := c.Save(src, Normal, thumbImage(100, 50, color.RGBA{255, 0, 0, 255})); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(c.Dir(), "normal", Name(src.URI))
	got, err := c.Find(src, Normal)
	if err != nil || got != p {
		t.Fatalf("Find = %q, %v; want %q", got, err, p)
	}
	img, err := c.Load(src, Normal)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 100 || img.Bounds().Dy() != 50 {
		t.Errorf("bounds %v", img.Bounds())
	}
	if r, _, _, _ := img.At(10, 10).RGBA(); r != 0xffff {
		t.Errorf("pixel %v", img.At(10, 10))
	}
	b, _ := os.ReadFile(p)
	ti, err := readInfo(b)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"Thumb::URI": src.URI, "Thumb::MTime": "1700000000", "Thumb::Size": "1234",
		"Thumb::Mimetype": "image/jpeg", "Software": "test-1.0"}
	if fmt.Sprint(ti.text) != fmt.Sprint(want) {
		t.Errorf("chunks %v", ti.text)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
			t.Errorf("file mode %v", fi.Mode())
		}
		if fi, _ := os.Stat(filepath.Dir(p)); fi.Mode().Perm() != 0o700 {
			t.Errorf("folder mode %v", fi.Mode())
		}
		// A thumbnail replaced over a looser file still ends up 0600.
		os.Chmod(p, 0o644)
		if err := c.Save(src, Normal, thumbImage(100, 50, color.RGBA{255, 0, 0, 255})); err != nil {
			t.Fatal(err)
		}
		if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
			t.Errorf("file mode after replace %v", fi.Mode())
		}
	}
	// Other sizes are separate.
	if _, err := c.Load(src, Large); !errors.Is(err, ErrNotFound) {
		t.Errorf("Load Large: %v", err)
	}
	// Out of date: another time, another size, another URI.
	for _, s := range []Source{
		{URI: src.URI, MTime: src.MTime.Add(time.Second), Size: src.Size},
		{URI: src.URI, MTime: src.MTime, Size: 99},
	} {
		if _, err := c.Load(s, Normal); !errors.Is(err, ErrNotFound) {
			t.Errorf("Load(%v): %v", s, err)
		}
	}
	// Sub-second differences and an unknown size still match.
	if _, err := c.Load(Source{URI: src.URI, MTime: src.MTime.Add(time.Millisecond)}, Normal); err != nil {
		t.Errorf("Load without size: %v", err)
	}
	if _, err := c.Load(src, 100); !errors.Is(err, ErrSize) {
		t.Errorf("size 100: %v", err)
	}
	if err := c.Save(Source{URI: "file:///é", MTime: src.MTime}, Normal, thumbImage(1, 1, color.Black)); err == nil {
		t.Error("non-ASCII URI saved")
	}
	if err := c.Save(Source{URI: "file:///x"}, Normal, thumbImage(1, 1, color.Black)); err == nil {
		t.Error("zero MTime saved")
	}
}

func TestThumbnailSaveScales(t *testing.T) {
	c := thumbCache(t, "")
	src := thumbSource()
	if err := c.Save(src, Normal, thumbImage(1000, 250, color.White)); err != nil {
		t.Fatal(err)
	}
	img, err := c.Load(src, Normal)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, 128, 32) {
		t.Errorf("bounds %v", img.Bounds())
	}
}

func TestThumbnailRejectsBadFiles(t *testing.T) {
	c := thumbCache(t, "")
	src := thumbSource()
	p := c.Path(src.URI, Normal)
	os.MkdirAll(filepath.Dir(p), 0o700)
	// Too large for the normal folder.
	big, _ := encode(thumbImage(200, 10, color.White), []string{"Thumb::URI", src.URI, "Thumb::MTime", "1700000000"})
	good, _ := encode(thumbImage(20, 10, color.White), []string{"Thumb::URI", src.URI, "Thumb::MTime", "1700000000"})
	noMTime, _ := encode(thumbImage(20, 10, color.White), []string{"Thumb::URI", src.URI})
	badCRC := bytes.Clone(good)
	badCRC[40] ^= 1
	for name, data := range map[string][]byte{
		"big": big, "truncated": good[:len(good)-20], "no mtime": noMTime, "crc": badCRC,
		"garbage": []byte("not a png at all"), "empty": nil,
	} {
		os.WriteFile(p, data, 0o600)
		if _, err := c.Load(src, Normal); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: Load: %v", name, err)
		}
		if _, err := c.Find(src, Normal); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: Find: %v", name, err)
		}
	}
	os.WriteFile(p, good, 0o600)
	if _, err := c.Load(src, Normal); err != nil {
		t.Errorf("good: %v", err)
	}
}

func TestThumbnailFailures(t *testing.T) {
	src := thumbSource()
	if err := thumbCache(t, "").SaveFailure(src); !errors.Is(err, ErrNoApp) {
		t.Errorf("SaveFailure without App: %v", err)
	}
	c := thumbCache(t, "app-2")
	if c.Failed(src) {
		t.Error("Failed before SaveFailure")
	}
	if err := c.SaveFailure(src); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.Dir(), "fail", "app-2", Name(src.URI))); err != nil {
		t.Error(err)
	}
	if !c.Failed(src) {
		t.Error("Failed after SaveFailure")
	}
	changed := src
	changed.MTime = changed.MTime.Add(time.Hour)
	if c.Failed(changed) {
		t.Error("Failed for a changed file")
	}
	// Another program's failures are its own.
	other, _ := New(&Options{Dir: c.Dir(), App: "other"})
	if other.Failed(src) {
		t.Error("Failed for another App")
	}
	c.Save(src, Large, thumbImage(2, 2, color.White))
	if err := c.Delete(src.URI); err != nil {
		t.Fatal(err)
	}
	if c.Failed(src) {
		t.Error("Failed after Delete")
	}
	if _, err := c.Load(src, Large); !errors.Is(err, ErrNotFound) {
		t.Errorf("Load after Delete: %v", err)
	}
	if err := c.Delete(src.URI); err != nil {
		t.Errorf("second Delete: %v", err)
	}
}

func thumbWrite(t *testing.T, dir, name string, img image.Image) string {
	t.Helper()
	var buf bytes.Buffer
	png.Encode(&buf, img)
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestThumbnailThumbnail(t *testing.T) {
	c := thumbCache(t, "app")
	files := t.TempDir()
	p := thumbWrite(t, files, "wide (1).png", thumbImage(600, 300, color.RGBA{0, 0, 255, 255}))
	ctx := context.Background()
	img, err := c.Thumbnail(ctx, p, Large)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, 256, 128) {
		t.Errorf("bounds %v", img.Bounds())
	}
	src, _ := SourceFor(p)
	if _, err := c.Find(src, Large); err != nil {
		t.Errorf("not saved: %v", err)
	}
	// A second call reads the cache: make the file unreadable as an
	// image but keep its time and size, and the thumbnail still comes.
	fi, _ := os.Stat(p)
	data, _ := os.ReadFile(p)
	os.WriteFile(p, bytes.Repeat([]byte{'x'}, len(data)), 0o600)
	os.Chtimes(p, fi.ModTime(), fi.ModTime())
	if _, err := c.Thumbnail(ctx, p, Large); err != nil {
		t.Errorf("cached: %v", err)
	}
	// A new version is remade, fails, and the failure is recorded.
	os.Chtimes(p, fi.ModTime().Add(time.Hour), fi.ModTime().Add(time.Hour))
	if _, err := c.Thumbnail(ctx, p, Large); !errors.Is(err, ErrFailed) || !errors.Is(err, image.ErrFormat) {
		t.Errorf("garbage: %v", err)
	}
	src, _ = SourceFor(p)
	if !c.Failed(src) {
		t.Error("failure not recorded")
	}
	// The recorded failure answers at once: the file is not decoded
	// again, so the cause is not wrapped.
	if _, err := c.Thumbnail(ctx, p, Large); !errors.Is(err, ErrFailed) || errors.Is(err, image.ErrFormat) {
		t.Errorf("recorded: %v", err)
	}
	// Files in the cache itself are refused.
	if _, err := c.Thumbnail(ctx, c.Path(src.URI, Large), Normal); !errors.Is(err, ErrInCache) {
		t.Errorf("in cache: %v", err)
	}
	if _, err := c.Thumbnail(ctx, filepath.Join(files, "missing.png"), Normal); err == nil || errors.Is(err, ErrFailed) {
		t.Errorf("missing: %v", err)
	}
}

// thumbOriented returns a 4×2 PNG, left half red and right half blue,
// with an eXIf chunk giving orientation o.
func thumbOriented(o uint16) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 4, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 4; x++ {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 2 {
				c = color.RGBA{0, 0, 255, 255}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	b := buf.Bytes()
	tiff := []byte("II*\x00\x08\x00\x00\x00\x01\x00")
	tiff = binary.LittleEndian.AppendUint16(tiff, 0x0112)
	tiff = binary.LittleEndian.AppendUint16(tiff, 3)
	tiff = binary.LittleEndian.AppendUint32(tiff, 1)
	tiff = binary.LittleEndian.AppendUint16(tiff, o)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	out := append([]byte{}, b[:33]...)
	out = appendChunk(out, "eXIf", string(tiff))
	return append(out, b[33:]...)
}

func TestThumbnailMake(t *testing.T) {
	ctx := context.Background()
	img, err := Make(ctx, bytes.NewReader(thumbOriented(6)), Normal, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Rotated 90° clockwise: 2×4, red on top, blue below.
	if img.Bounds() != image.Rect(0, 0, 2, 4) {
		t.Fatalf("bounds %v", img.Bounds())
	}
	if r, _, b, _ := img.At(0, 0).RGBA(); r != 0xffff || b != 0 {
		t.Errorf("top %v", img.At(0, 0))
	}
	if r, _, b, _ := img.At(1, 3).RGBA(); r != 0 || b != 0xffff {
		t.Errorf("bottom %v", img.At(1, 3))
	}
	img, err = Make(ctx, bytes.NewReader(thumbOriented(1)), Normal, nil)
	if err != nil || img.Bounds() != image.Rect(0, 0, 4, 2) {
		t.Errorf("orientation 1: %v, %v", img.Bounds(), err)
	}

	data := thumbOriented(1)
	if _, err := Make(ctx, bytes.NewReader(data), Normal, &MakeOptions{MaxPixels: 7}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxPixels: %v", err)
	}
	if _, err := Make(ctx, bytes.NewReader(data), Normal, &MakeOptions{MaxFileBytes: 10}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxFileBytes: %v", err)
	}
	if _, err := Make(ctx, strings.NewReader("hello"), Normal, nil); !errors.Is(err, image.ErrFormat) {
		t.Errorf("garbage: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Make(cctx, bytes.NewReader(data), Normal, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestThumbnailScale(t *testing.T) {
	for _, tc := range []struct{ w, h, size, ww, wh int }{
		{1000, 500, 128, 128, 64},
		{500, 1000, 128, 64, 128},
		{1, 1000, 128, 1, 128},
		{1000, 1, 256, 256, 1},
		{100, 50, 128, 100, 50},
		{300, 300, 0, 1, 1},
	} {
		img := image.NewNRGBA(image.Rect(5, 5, 5+tc.w, 5+tc.h))
		got := Scale(img, Size(tc.size)).Bounds()
		if got != image.Rect(0, 0, tc.ww, tc.wh) {
			t.Errorf("Scale %dx%d to %d = %v", tc.w, tc.h, tc.size, got)
		}
	}
	// Colour survives the BGRA round trip.
	s := Scale(thumbImage(256, 256, color.RGBA{200, 100, 50, 255}), Normal)
	if c := s.RGBAAt(64, 64); c != (color.RGBA{200, 100, 50, 255}) {
		t.Errorf("colour %v", c)
	}
	// The last pixel, so that a resize short by a row or column shows.
	if c := s.RGBAAt(127, 127); c != (color.RGBA{200, 100, 50, 255}) {
		t.Errorf("last pixel %v", c)
	}
	w := Scale(thumbImage(300, 100, color.RGBA{10, 20, 30, 255}), Normal)
	if c := w.RGBAAt(127, 42); c != (color.RGBA{10, 20, 30, 255}) {
		t.Errorf("last pixel, wide: %v (bounds %v)", c, w.Bounds())
	}
}

// The largest MaxFileBytes does not overflow into reading nothing.
func TestThumbnailHugeMaxFileBytes(t *testing.T) {
	c, err := New(&Options{Dir: t.TempDir(), App: "app", Make: MakeOptions{MaxFileBytes: math.MaxInt64}})
	if err != nil {
		t.Fatal(err)
	}
	p := thumbWrite(t, t.TempDir(), "cat.png", thumbImage(20, 10, color.White))
	if _, err := c.Thumbnail(context.Background(), p, Normal); err != nil {
		t.Fatal(err)
	}
	if src, err := SourceFor(p); err != nil || c.Failed(src) {
		t.Errorf("a failure was recorded (%v)", err)
	}
}

// A cache that cannot be read does not stop the image from being made.
func TestThumbnailUnreadableCache(t *testing.T) {
	c := thumbCache(t, "app")
	// A file where the folder of the size should be.
	if err := os.WriteFile(filepath.Join(c.Dir(), "normal"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p := thumbWrite(t, t.TempDir(), "cat.png", thumbImage(20, 10, color.White))
	img, err := c.Thumbnail(context.Background(), p, Normal)
	if img == nil {
		t.Fatalf("no thumbnail: %v", err)
	}
	if err == nil {
		t.Error("the failed save is not reported")
	}
}

// TestThumbnailEmptyFile checks that an empty file (most likely still
// being written) is not recorded as a failure, so that the finished
// file, with the same mtime second, gets its thumbnail.
func TestThumbnailEmptyFile(t *testing.T) {
	c := thumbCache(t, "app")
	files := t.TempDir()
	ctx := context.Background()
	p := filepath.Join(files, "new.png")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(1700000000, 0)
	os.Chtimes(p, t0, t0)
	if _, err := c.Thumbnail(ctx, p, Normal); !errors.Is(err, ErrFailed) {
		t.Fatalf("empty file: %v", err)
	}
	thumbWrite(t, files, "new.png", thumbImage(10, 10, color.White))
	t1 := t0.Add(300 * time.Millisecond)
	os.Chtimes(p, t1, t1)
	if _, err := c.Thumbnail(ctx, p, Normal); err != nil {
		t.Errorf("finished file: %v", err)
	}
}

// thumbChunks returns a PNG signature and IHDR followed by the chunks
// given as type, data pairs, then IEND.
func thumbChunks(chunks ...string) []byte {
	good, _ := encode(thumbImage(3, 2, color.White), nil)
	b := append([]byte{}, good[:33]...)
	for i := 0; i+1 < len(chunks); i += 2 {
		b = appendChunk(b, chunks[i], chunks[i+1])
	}
	return appendChunk(b, "IEND", "")
}

func TestThumbnailReadInfo(t *testing.T) {
	b := thumbChunks("tEXt", "a\x00one", "tEXt", "b\x00two", "zzZz", "skip", "tEXt", "a\x00dup", "tEXt", "nokey")
	ti, err := readInfo(b)
	if err != nil {
		t.Fatal(err)
	}
	if ti.w != 3 || ti.h != 2 {
		t.Errorf("size %dx%d", ti.w, ti.h)
	}
	if want := map[string]string{"a": "one", "b": "two"}; fmt.Sprint(ti.text) != fmt.Sprint(want) {
		t.Errorf("text %v, want %v (first of a duplicate key wins)", ti.text, want)
	}

	// Truncated: the last chunk's length runs one byte past the end, or
	// the file stops inside a chunk header.
	for cut := 1; cut <= 12; cut++ {
		if _, err := readInfo(b[:len(b)-cut]); err == nil {
			t.Errorf("cut %d: no error", cut)
		}
	}
	long := bytes.Clone(b)
	binary.BigEndian.PutUint32(long[len(long)-12:], 1)
	if _, err := readInfo(long); !errors.Is(err, errPNG) {
		t.Errorf("IEND length 1 at the end: %v", err)
	}

	// A damaged chunk fails its checksum.
	bad := bytes.Clone(b)
	bad[33+8] ^= 1
	if _, err := readInfo(bad); err == nil || errors.Is(err, errPNG) {
		t.Errorf("checksum: %v", err)
	}

	// maxChunks counts IHDR and IEND too.
	many := func(n int) []byte {
		cs := make([]string, 0, 2*n)
		for range n {
			cs = append(cs, "tEXt", "k\x00v")
		}
		return thumbChunks(cs...)
	}
	if _, err := readInfo(many(maxChunks - 2)); err != nil {
		t.Errorf("%d chunks: %v", maxChunks, err)
	}
	if _, err := readInfo(many(maxChunks - 1)); err == nil {
		t.Errorf("%d chunks: no error", maxChunks+1)
	}
}

func FuzzThumbnailReadInfo(f *testing.F) {
	good, _ := encode(thumbImage(3, 3, color.White), []string{"Thumb::URI", "file:///a", "Thumb::MTime", "1"})
	f.Add(good)
	f.Add([]byte(pngSig))
	several := thumbChunks("tEXt", "a\x00one", "tEXt", "b\x00two", "tEXt", "a\x00dup")
	f.Add(several)
	f.Add(several[:len(several)-5])
	f.Fuzz(func(t *testing.T, b []byte) {
		ti, err := readInfo(b)
		if err == nil {
			ti.valid(Source{URI: "file:///a", MTime: time.Unix(1, 0)})
		}
	})
}
