package tags

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

// TestTagsWriteRawValues: values Read shows changed (invalid UTF-8 as
// U+FFFD, trailing NULs cut) or not at all (empty) are written back as
// the file holds them when the caller leaves them alone (#575).
func TestTagsWriteRawValues(t *testing.T) {
	t.Run("vorbis", func(t *testing.T) {
		in := tagsWriteFLAC(t, tagsVorbisComments("TITLE=x", "ARTIST=Bj\xf6rk", "LYRICIST=Bj\xf6rk",
			"MOOD=", "WEIRD=\x00", "TAIL=v\x00", "LYRICIST=Bj\xfcrk"))
		tg := tagsMust(tagsRead(t, in, nil))
		if tg.Artist != "Bj\uFFFDrk" {
			t.Fatalf("artist %q", tg.Artist) // Read's values stay as they were
		}
		tg.Title = "y" // unrelated change
		b, err := tagsWrite(t, in, tg, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, kv := range []string{"ARTIST=Bj\xf6rk", "LYRICIST=Bj\xf6rk", "LYRICIST=Bj\xfcrk", "MOOD=", "WEIRD=\x00", "TAIL=v\x00", "TITLE=y"} {
			if !bytes.Contains(b, []byte(kv)) {
				t.Errorf("%q not written back", kv)
			}
		}
		if bytes.Contains(b, []byte("\uFFFD")) {
			t.Error("U+FFFD written")
		}
		// Both LYRICIST values show as the same Field; they are matched
		// to the stored bytes in file order.
		if i, j := bytes.Index(b, []byte("LYRICIST=Bj\xf6rk")), bytes.Index(b, []byte("LYRICIST=Bj\xfcrk")); i < 0 || j < i {
			t.Errorf("LYRICIST values out of file order (%d, %d)", i, j)
		}
		// A changed value is written as given; a removed one goes.
		tg = tagsMust(tagsRead(t, b, nil))
		tg.Artist = "Björk"
		tg.Fields = slices.DeleteFunc(tg.Fields, func(f Field) bool { return f.Key == "TAIL" })
		b, err = tagsWrite(t, b, tg, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(b, []byte("ARTIST=Björk")) || bytes.Contains(b, []byte("ARTIST=Bj\xf6rk")) || bytes.Contains(b, []byte("TAIL=")) {
			t.Error("changed or removed values written back raw")
		}
		if !bytes.Contains(b, []byte("LYRICIST=Bj\xf6rk")) {
			t.Error("LYRICIST lost on the second write")
		}
		// A value set under an empty comment's key replaces it.
		tg = tagsMust(tagsRead(t, b, nil))
		tg.Fields = append(tg.Fields, Field{Key: "MOOD", Value: "calm"})
		if b, err = tagsWrite(t, b, tg, nil); err != nil || bytes.Contains(b, []byte("MOOD=\x00")) ||
			!bytes.Contains(b, []byte("MOOD=calm")) || bytes.Count(b, []byte("MOOD=")) != 1 {
			t.Errorf("MOOD=calm: %v", err)
		}
	})
	t.Run("vorbis-same-key", func(t *testing.T) {
		// An empty comment next to a stored value of its key stays.
		in := tagsWriteFLAC(t, tagsVorbisComments("TITLE=x", "MOOD=", "MOOD=h\xf6"))
		tg := tagsMust(tagsRead(t, in, nil))
		tg.Title = "y"
		b, err := tagsWrite(t, in, tg, nil)
		if err != nil || bytes.Count(b, []byte("MOOD=")) != 2 || !bytes.Contains(b, []byte("MOOD=h\xf6")) {
			t.Errorf("MOOD comments not kept (%v)", err)
		}
	})
	t.Run("ape", func(t *testing.T) {
		ape := tagsAPE([][3]string{{"Title", "T", ""}, {"Artist", "Bj\xf6rk", ""}, {"Mood", "", ""}, {"Lyricist", "a\x00Bj\xf6rk", ""}})
		in := slices.Concat(tagsMP3Audio(t), ape)
		tg := tagsMust(tagsRead(t, in, nil))
		tg.Title = "U"
		b, err := tagsWrite(t, in, tg, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range []string{"Artist\x00Bj\xf6rk", "Mood\x00", "Lyricist\x00a\x00Bj\xf6rk"} {
			if !bytes.Contains(b, []byte(v)) {
				t.Errorf("%q not written back", v)
			}
		}
		if bytes.Contains(b[len(b)-200:], []byte("\uFFFD")) {
			t.Error("U+FFFD written")
		}
	})
	t.Run("mp4", func(t *testing.T) {
		in := tagsMP4AddItems(t, mp4Box("\xa9lyr", mp4Data(1, []byte("Bj\xf6rk"))))
		tg := tagsMust(tagsRead(t, in, nil))
		tg.Title = "y"
		b, err := tagsWrite(t, in, tg, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(b, mp4Box("\xa9lyr", mp4Data(1, []byte("Bj\xf6rk")))) {
			t.Error("©lyr not written back")
		}
	})
}

// TestTagsWriteVorbisEmptyAmplify: Vorbis comments with no value, which
// Write keeps (#575), count against Limits.MaxFields, so a block of
// many tiny "A=" comments cannot make Write hold one string per comment.
func TestTagsWriteVorbisEmptyAmplify(t *testing.T) {
	const K = 1 << 20
	kv := make([]string, K+1)
	kv[0] = "TITLE=x"
	for i := 1; i <= K; i++ {
		kv[i] = "A="
	}
	in := tagsWriteFLAC(t, tagsVorbisComments(kv...))
	tg := tagsMust(tagsRead(t, in, nil))
	tg.Title = "y"
	var err error
	total, live := tagsAllocated(func() { _, err = tagsWrite(t, in, tg, nil) })
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("Write: %v, want ErrTooLarge", err)
	}
	if live > 4*int64(len(in)) || total > 16*int64(len(in)) {
		t.Errorf("Write keeps %d bytes (allocates %d) for a %d-byte file", live, total, len(in))
	}
	// Within the limit they are kept.
	b, err := tagsWrite(t, tagsWriteFLAC(t, tagsVorbisComments(kv[:100]...)), tg, nil)
	if err != nil || bytes.Count(b, []byte("\x02\x00\x00\x00A=")) != 99 {
		t.Errorf("empty comments not kept within the limit: %v", err)
	}
}
