package websocket_test

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"

	"git.radon.win/radon/radlib-go/v2/net/websocket"
)

// An echo server and a client talking to it.
func Example() {
	up := &websocket.Upgrader{Compression: true}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return // Upgrade already replied with an HTTP error
		}
		defer c.CloseNow()
		for {
			typ, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			if err := c.WriteMessage(typ, msg); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	d := &websocket.Dialer{Compression: true}
	c, _, err := d.Dial(context.Background(), url)
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close(websocket.StatusNormal, "")
	c.WriteMessage(websocket.Text, []byte("hello"))
	_, msg, _ := c.ReadMessage()
	fmt.Println(string(msg), c.Compressed())
	// Output: hello true
}
