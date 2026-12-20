package download_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/net/download"
	"git.radon.win/radon/radgo/radlib/net/retry"
	"git.radon.win/radon/radgo/radlib/web/sri"
)

// A server on loopback stands in for the real one.
func exampleServer() *httptest.Server {
	body := strings.Repeat("radlib ", 1000)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Disposition", `attachment; filename*=UTF-8''r%C3%A9sum%C3%A9.txt`)
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(body))
	}))
}

func ExampleFile() {
	srv := exampleServer()
	defer srv.Close()
	dir, _ := os.MkdirTemp("", "download-example")
	defer os.RemoveAll(dir)

	want := sha256.Sum256([]byte(strings.Repeat("radlib ", 1000)))
	res, err := download.File(context.Background(), srv.URL+"/notes.txt", filepath.Join(dir, "notes.txt"), &download.Options{
		Hash: sha256.New,
		Sum:  want[:],
		OnProgress: func(p download.Progress) {
			if p.Done == p.Total {
				fmt.Printf("done: %d of %d bytes\n", p.Done, p.Total)
			}
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(filepath.Base(res.Name), res.Size)
	// Output:
	// done: 7000 of 7000 bytes
	// notes.txt 7000
}

func ExampleToDir() {
	srv := exampleServer()
	defer srv.Close()
	dir, _ := os.MkdirTemp("", "download-example")
	defer os.RemoveAll(dir)

	opt := &download.Options{
		Integrity: sri.Sum(sri.SHA384, []byte(strings.Repeat("radlib ", 1000))),
		Retry:     &retry.Options{MaxAttempts: 5},
		Limiter:   retry.NewLimiter(50<<20, 64<<10, nil), // 50 MiB/s
	}
	for range 2 {
		res, err := download.ToDir(context.Background(), srv.URL+"/get?id=7", dir, opt)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(filepath.Base(res.Name))
	}
	// Output:
	// résumé.txt
	// résumé (1).txt
}

func ExampleSafeName() {
	_, name := download.ParseDisposition(`attachment; filename="../../.config/autostart/x.desktop"`)
	fmt.Println(download.SafeName(name))
	fmt.Println(download.SafeName("CON.txt"))
	fmt.Printf("%q\n", download.SafeName(".."))
	// Output:
	// _.._.config_autostart_x.desktop
	// _CON.txt
	// ""
}

// A Reader lets archive/zip read one member of a remote archive: only
// the blocks with the directory and that member are fetched.
func ExampleNewReader() {
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	for _, name := range []string{"readme.txt", "big.bin"} {
		w, _ := zw.Create(name)
		if name == "readme.txt" {
			io.WriteString(w, "hello from inside the archive\n")
		} else {
			w.Write(bytes.Repeat([]byte{0xAA}, 1<<20))
		}
	}
	zw.Close()
	archive := zbuf.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"a1"`)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(archive))
	}))
	defer srv.Close()

	r, err := download.NewReader(context.Background(), srv.URL+"/files.zip", &download.ReaderOptions{BlockSize: 4 << 10})
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	zr, err := zip.NewReader(r, r.Size())
	if err != nil {
		log.Fatal(err)
	}
	f, err := zr.Open("readme.txt")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	io.Copy(os.Stdout, f)
	// Output:
	// hello from inside the archive
}
