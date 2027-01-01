package demux_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/download"
)

// A file on a server gives the same packets as the file on disk, seeks
// included, when it is read through download.Reader.
func TestOpenURL(t *testing.T) {
	for _, file := range files {
		data, err := os.ReadFile(file.name)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeContent(w, r, "f", time.Unix(1e9, 0), bytes.NewReader(data))
		}))
		r, err := download.NewReader(context.Background(), srv.URL, &download.ReaderOptions{BlockSize: 4096, CacheBlocks: 8, ReadAhead: 3})
		if err != nil {
			t.Fatal(file.name, err)
		}
		_, want := read(t, bytes.NewReader(data))
		f, got := read(t, r)
		if len(got) != len(want) {
			t.Fatalf("%s: %d packets, want %d", file.name, len(got), len(want))
		}
		for i := range got {
			if got[i].PTS != want[i].PTS || !bytes.Equal(got[i].Data, want[i].Data) {
				t.Fatalf("%s: packet %d differs", file.name, i)
			}
		}
		if err := f.Seek(0, 0); err != nil {
			t.Fatal(file.name, err)
		}
		if _, err := f.ReadPacket(); err != nil && err != io.EOF {
			t.Fatal(file.name, err)
		}
		r.Close()
		srv.Close()
	}
}
