package dash_test

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"

	"git.radon.win/radon/radgo/radlib/media/dash"
)

func ExampleOpen() {
	server := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	defer server.Close()

	r, err := dash.Open(context.Background(), server.URL+"/vp9/m.mpd", &dash.Options{MaxHeight: 720, Language: "en"})
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	for _, t := range r.Tracks() {
		fmt.Println(t.ID, t.Kind, t.Codec)
	}
	packets := map[int]int{}
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatal(err)
		}
		packets[p.Track]++ // decode p with video/decode or a sound decoder
	}
	fmt.Println(r.Duration(), packets[1], "pictures")
	// Output:
	// 1 video vp9
	// 2 audio opus
	// 6s 150 pictures
}

func ExampleReader_Representations() {
	server := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	defer server.Close()

	r, err := dash.Open(context.Background(), server.URL+"/vp9/m.mpd", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close()
	for _, v := range r.Representations() {
		fmt.Printf("%v %s %dx%d, %d kbit/s\n", v.Kind, v.Codecs, v.Width, v.Height, v.Bandwidth/1000)
	}
	// Output:
	// video vp09.00.10.08 96x64, 20 kbit/s
	// video vp09.00.10.08 192x128, 60 kbit/s
	// audio opus 0x0, 16 kbit/s
}
