package sse_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/sse"
)

func ExampleDecoder() {
	stream := "event: greeting\ndata: hello\ndata: world\nid: 7\n\n: a comment\ndata: bye\n\n"
	d := sse.NewDecoder(strings.NewReader(stream))
	for {
		ev, err := d.Next()
		if err != nil {
			break
		}
		fmt.Printf("%s %q id=%s\n", ev.Type, ev.Data, ev.ID)
	}
	// Output:
	// greeting "hello\nworld" id=7
	// message "bye" id=7
}

func ExampleWriter() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw, err := sse.NewWriter(w)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		sw.Send(sse.Event{Type: "tick", Data: "1"})
		sw.Send(sse.Event{Type: "tick", Data: "2"})
	}))
	defer srv.Close()

	done := errors.New("done")
	n := 0
	c := &sse.Client{}
	c.Stream(context.Background(), srv.URL, func(ev sse.Event) error {
		fmt.Println(ev.Type, ev.Data)
		if n++; n == 2 {
			return done // stop instead of reconnecting
		}
		return nil
	})
	// Output:
	// tick 1
	// tick 2
}
