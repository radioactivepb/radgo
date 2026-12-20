// Command autobahn runs net/websocket against the Autobahn|Testsuite.
//
// Server (tested by Autobahn's fuzzingclient):
//
//	go run ./net/websocket/testdata/autobahn -server :9001
//	docker run --rm --net=host -v $PWD/net/websocket/testdata/autobahn:/config \
//	    -v /tmp/ab:/reports crossbario/autobahn-testsuite \
//	    wstest -m fuzzingclient -s /config/fuzzingclient.json
//
// Client (against Autobahn's fuzzingserver):
//
//	docker run --rm --net=host -v $PWD/net/websocket/testdata/autobahn:/config \
//	    -v /tmp/ab:/reports crossbario/autobahn-testsuite \
//	    wstest -m fuzzingserver -s /config/fuzzingserver.json &
//	go run ./net/websocket/testdata/autobahn -client ws://127.0.0.1:9002
//
// Reports land in /tmp/ab; -check prints any case that is not OK,
// NON-STRICT or INFORMATIONAL.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"

	"git.radon.win/radon/radgo/radlib/net/websocket"
)

func echo(c *websocket.Conn) {
	defer c.CloseNow()
	for {
		typ, r, err := c.NextReader()
		if err != nil {
			return
		}
		w, err := c.NextWriter(typ)
		if err != nil {
			return
		}
		if _, err := io.Copy(w, r); err != nil {
			w.Close()
			return
		}
		if err := w.Close(); err != nil {
			return
		}
	}
}

func main() {
	srv := flag.String("server", "", "listen address for the echo server")
	cli := flag.String("client", "", "fuzzingserver URL")
	check := flag.String("check", "", "index.json to check")
	flag.Parse()
	switch {
	case *srv != "":
		u := &websocket.Upgrader{Compression: true, MaxMessageSize: 64 << 20}
		log.Fatal(http.ListenAndServe(*srv, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := u.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			echo(c)
		})))
	case *cli != "":
		ctx := context.Background()
		c, _, err := websocket.Dial(ctx, *cli+"/getCaseCount")
		if err != nil {
			log.Fatal(err)
		}
		_, b, err := c.ReadMessage()
		if err != nil {
			log.Fatal(err)
		}
		c.CloseNow()
		n, _ := strconv.Atoi(string(b))
		d := &websocket.Dialer{Compression: true, MaxMessageSize: 64 << 20}
		for i := 1; i <= n; i++ {
			c, _, err := d.Dial(ctx, fmt.Sprintf("%s/runCase?case=%d&agent=radlib-go", *cli, i))
			if err != nil {
				log.Printf("case %d: %v", i, err)
				continue
			}
			echo(c)
		}
		c, _, err = websocket.Dial(ctx, *cli+"/updateReports?agent=radlib-go")
		if err == nil {
			c.Close(websocket.StatusNormal, "")
		}
	case *check != "":
		b, err := os.ReadFile(*check)
		if err != nil {
			log.Fatal(err)
		}
		var idx map[string]map[string]struct{ Behavior, BehaviorClose string }
		if err := json.Unmarshal(b, &idx); err != nil {
			log.Fatal(err)
		}
		bad, total := 0, 0
		for agent, cases := range idx {
			for id, r := range cases {
				total++
				ok := func(s string) bool { return s == "OK" || s == "NON-STRICT" || s == "INFORMATIONAL" }
				if !ok(r.Behavior) || !ok(r.BehaviorClose) {
					bad++
					fmt.Println(agent, id, r.Behavior, r.BehaviorClose)
				}
			}
		}
		fmt.Printf("%d cases, %d not OK\n", total, bad)
		if bad > 0 {
			os.Exit(1)
		}
	default:
		flag.Usage()
	}
}
