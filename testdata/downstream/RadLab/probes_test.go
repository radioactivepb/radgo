// Radlab drives one small task through each of many packages, as an app
// that uses much of radgo at once would.
package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/compress/zstd"
	"git.radon.win/radon/radgo/radlib/crypto/chacha20poly1305"
	"git.radon.win/radon/radgo/radlib/doc/markdown"
	"git.radon.win/radon/radgo/radlib/doc/xlsx"
	"git.radon.win/radon/radgo/radlib/encoding/cbor"
	"git.radon.win/radon/radgo/radlib/encoding/msgpack"
	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radlib/encoding/yaml"
	"git.radon.win/radon/radgo/radlib/image/bmp"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/image/qr"
	"git.radon.win/radon/radgo/radlib/image/tiff"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/wav"
	"git.radon.win/radon/radgo/radlib/storage/kv"
	"git.radon.win/radon/radgo/radlib/storage/lru"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/text/fts"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radui/widget"
)

type probe struct {
	group, name string
	run         func()
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
func require(ok bool, why string) {
	if !ok {
		panic(why)
	}
}
func scratch() string { d, err := os.MkdirTemp("", "radlab-"); check(err); return d }

func audioProbe() {
	d := scratch()
	defer os.RemoveAll(d)
	f, err := os.Create(filepath.Join(d, "impulse.wav"))
	check(err)
	defer f.Close()
	w, err := wav.NewWriter(f, audio.Format{SampleRate: 48000, Channels: 1, BitsPerSample: 16}, nil)
	check(err)
	samples := make([]float32, 4800)
	samples[2400] = 0.5
	check(w.WriteFloat32(samples))
	check(w.Close())
	_, err = f.Seek(0, 0)
	check(err)
	r, err := wav.NewReader(f, nil)
	check(err)
	require(r.Length() == 4800 && r.Format().SampleRate == 48000, "wrong PCM header")
	check(r.SeekFrame(2399))
	out := make([]float32, 3)
	n, err := audio.ReadFull(r, out)
	check(err)
	require(n == 3 && out[0] == 0 && out[1] > .499 && out[1] < .501 && out[2] == 0, "PCM impulse moved")
}
func videoProbe() {
	dst := gfx.NewSurface(64, 48)
	for i := range 60 {
		luma := byte(16 + 219*(i%2))
		f := video.Frame{Width: 64, Height: 48, Format: video.I420, Planes: [3][]byte{bytes.Repeat([]byte{luma}, 3072), bytes.Repeat([]byte{128}, 768), bytes.Repeat([]byte{128}, 768)}, Stride: [3]int{64, 32, 32}}
		check(f.Check())
		f.DrawTo(dst)
		r, g, b, _ := dst.At(31, 24).RGBA()
		require((i%2 == 0 && max(r, g, b) < 6000) || (i%2 == 1 && min(r, g, b) > 57000), "unexpected black/white levels")
	}
}
func cryptoProbe() {
	key := make([]byte, chacha20poly1305.KeySize)
	_, err := rand.Read(key)
	check(err)
	a, err := chacha20poly1305.New(key)
	check(err)
	nonce := make([]byte, a.NonceSize())
	_, err = rand.Read(nonce)
	check(err)
	msg := []byte("RadLab sample")
	sealed := a.Seal(nil, nonce, msg, nil)
	back, err := a.Open(nil, nonce, sealed, nil)
	check(err)
	require(bytes.Equal(msg, back), "AEAD plaintext mismatch")
}
func storageProbe() {
	d := scratch()
	defer os.RemoveAll(d)
	path := filepath.Join(d, "test.db")
	db, err := kv.Open(path, nil)
	check(err)
	defer db.Close()
	check(db.Update(func(tx *kv.Tx) error {
		b, err := tx.CreateBucketIfNotExists("sample")
		if err != nil {
			return err
		}
		for i := range 1000 {
			if err := b.Put([]byte(fmt.Sprintf("%04d", i)), []byte("ok")); err != nil {
				return err
			}
		}
		return nil
	}))
	cancel := errors.New("rollback")
	err = db.Update(func(tx *kv.Tx) error {
		b, err := tx.Bucket("sample")
		if err != nil {
			return err
		}
		if err = b.Delete([]byte("0000")); err != nil {
			return err
		}
		return cancel
	})
	require(errors.Is(err, cancel), "rollback lost")
	check(db.Close())
	db, err = kv.Open(path, nil)
	check(err)
	defer db.Close()
	check(db.View(func(tx *kv.Tx) error {
		b, err := tx.Bucket("sample")
		if err != nil {
			return err
		}
		n := 0
		for pair, err := range b.Scan(nil, nil) {
			if err != nil {
				return err
			}
			require(string(pair[0]) == fmt.Sprintf("%04d", n) && string(pair[1]) == "ok", "wrong key or value")
			n++
		}
		require(n == 1000, "wrong count")
		return nil
	}))
}
func editorProbe() {
	ed := widget.NewCodeEditor()
	ed.SetText("東京 a a")
	find := widget.NewFindBar(ed, nil)
	find.OpenReplace()
	find.SetQuery("a")
	find.SetReplacement("Ω")
	require(find.ReplaceAll() == 2 && ed.Text() == "東京 Ω Ω", "replace all")
	ed.Undo()
	require(ed.Text() == "東京 a a", "undo")
	ed.Redo()
	require(ed.Text() == "東京 Ω Ω", "redo")
}
func workbook() {
	var b bytes.Buffer
	w := xlsx.NewWriter(&b, nil)
	s, err := w.NewSheet("Results")
	check(err)
	check(s.WriteRow("東京", 42))
	check(w.Close())
	book, err := xlsx.Open(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
	check(err)
	rows, err := book.Sheet("Results").ReadAll()
	check(err)
	require(rows[0][0] == "東京" && rows[0][1] == "42", "cell mismatch")
}
func encodingProbe(marshal func(any) ([]byte, error), unmarshal func([]byte, any) error) func() {
	return func() {
		type sample struct {
			Title string
			Count int
		}
		in := sample{"Zürich 東京", 42}
		data, err := marshal(in)
		check(err)
		var out sample
		check(unmarshal(data, &out))
		require(in == out, "record changed")
	}
}
func pixel(tif bool) func() {
	return func() {
		m := image.NewRGBA(image.Rect(0, 0, 13, 7))
		m.SetRGBA(9, 3, color.RGBA{19, 110, 207, 255})
		var b bytes.Buffer
		if tif {
			check(tiff.Encode(&b, m, nil))
		} else {
			check(bmp.Encode(&b, m))
		}
		im, _, err := image.Decode(&b)
		check(err)
		require(im.Bounds() == m.Bounds() && color.RGBAModel.Convert(im.At(9, 3)) == m.RGBAAt(9, 3), "pixel mismatch")
	}
}
func probes() []probe {
	return []probe{
		{"Audio", "48 kHz WAV · seek and read an impulse", audioProbe},
		{"Video", "60 I420 frames · render and verify levels", videoProbe},
		{"Crypto", "ChaCha20-Poly1305 · authenticated round trip", cryptoProbe},
		{"Database", "KV · 1,000 rows, rollback and reopen", storageProbe},
		{"Storage", "LRU · retain recently accessed key", func() {
			c := lru.New[string, int](2, nil)
			c.Add("a", 1)
			c.Add("b", 2)
			c.Get("a")
			c.Add("c", 3)
			_, ok := c.Get("b")
			require(!ok, "wrong eviction")
		}},
		{"Storage", "Atomic replacement · read committed bytes", func() {
			d := scratch()
			defer os.RemoveAll(d)
			p := filepath.Join(d, "data")
			for _, s := range []string{"original", "updated"} {
				check(atomicfile.WriteFile(p, []byte(s), nil))
				b, err := os.ReadFile(p)
				check(err)
				require(string(b) == s, "wrong file")
			}
		}},
		{"Editor", "CodeEditor · replace, undo and redo", editorProbe},
		{"Editor", "Text buffer · grapheme navigation", func() {
			s := buffer.NewString("e\u0301🇩🇪Z").Snapshot()
			require(s.NextGrapheme(0) == 3 && s.NextGrapheme(3) == 11, "split grapheme")
		}},
		{"Search", "Full text · accent folding and prefix", func() {
			ix := fts.New(nil)
			ix.Add("1", fts.Field{Name: "body", Text: "Zürich tram"})
			require(ix.Count(fts.ParseQuery("zurich tr*")) == 1, "missing match")
		}},
		{"Documents", "XLSX · write and read a worksheet", workbook},
		{"Documents", "Markdown · table to HTML", func() {
			require(bytes.Contains(markdown.ToHTML([]byte("|A|B|\n|---|---|\n|1|2|"), nil), []byte("<table")), "missing table")
		}},
		{"Images", "BMP · verify pixel through image.Decode", pixel(false)},
		{"Images", "TIFF · verify pixel through image.Decode", pixel(true)},
		{"Images", "QR · encode via standard PNG then decode", func() {
			c, err := qr.Encode("RadLab", qr.M)
			check(err)
			var b bytes.Buffer
			check(png.Encode(&b, c.Image(6)))
			im, err := png.Decode(&b)
			check(err)
			out, err := qr.Decode(im)
			check(err)
			require(out.Text == "RadLab", "QR changed")
		}},
		{"Encoding", "CBOR · typed UTF-8 record", encodingProbe(cbor.Marshal, cbor.Unmarshal)},
		{"Encoding", "MessagePack · typed UTF-8 record", encodingProbe(msgpack.Marshal, msgpack.Unmarshal)},
		{"Encoding", "TOML · typed UTF-8 record", encodingProbe(toml.Marshal, toml.Unmarshal)},
		{"Encoding", "YAML · typed UTF-8 record", encodingProbe(yaml.Marshal, yaml.Unmarshal)},
		{"Compression", "Zstandard · repeated UTF-8 data", func() {
			var b bytes.Buffer
			w, err := zstd.NewWriter(&b, nil)
			check(err)
			src := strings.Repeat("東京 RadLab ", 5000)
			_, err = io.WriteString(w, src)
			check(err)
			check(w.Close())
			r := zstd.NewReader(&b)
			defer r.Close()
			data, err := io.ReadAll(r)
			check(err)
			require(string(data) == src, "data changed")
		}},
	}
}

func TestProbes(t *testing.T) {
	for _, p := range probes() {
		t.Run(p.group+"/"+p.name, func(t *testing.T) { p.run() })
	}
}
