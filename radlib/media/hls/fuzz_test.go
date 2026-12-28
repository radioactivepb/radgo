package hls

import (
	"bytes"
	"net/url"
	"os"
	"testing"
)

func FuzzPlaylist(f *testing.F) {
	for _, name := range []string{"testdata/split/master.m3u8", "testdata/ts/index.m3u8", "testdata/fmp4/index.m3u8", "testdata/aes/index.m3u8"} {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Add([]byte("#EXTM3U\n#EXT-X-BYTERANGE:5@3\n#EXT-X-MAP:URI=\"a\",BYTERANGE=\"9\"\n#EXTINF:1,\nb\n"))
	base, _ := url.Parse("https://example.org/a/b.m3u8")
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := parsePlaylist(bytes.NewReader(data), base)
		if err != nil {
			return
		}
		for _, s := range p.segments {
			if s.dur < 0 || s.start < 0 || s.length == 0 || s.length > 0 && s.off < 0 {
				t.Fatalf("segment %+v", s)
			}
		}
	})
}

func FuzzPacked(f *testing.F) {
	f.Add([]byte("ID3\x04\x00\x00\x00\x00\x00\x02ab\xff\xf1\x50\x80\x01\x3f\xfc\x01\x02"))
	f.Add([]byte("\xff\xfb\x90\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := newPacked(data, 0)
		if err != nil {
			return
		}
		for n := 0; ; n++ {
			if _, err := p.ReadPacket(); err != nil {
				return
			}
			if n > len(data) {
				t.Fatal("more packets than bytes")
			}
		}
	})
}
