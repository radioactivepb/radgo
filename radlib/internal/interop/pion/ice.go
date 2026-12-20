package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/pion/ice/v4"
)

// iceAgent runs a Pion ICE agent. Signalling is line based: it prints
// "CRED <ufrag> <pwd>", "CAND <candidate>" and "END", and reads the same
// from stdin. Once connected it echoes every datagram back.
func iceAgent(args []string) error {
	fs := flag.NewFlagSet("ice", flag.ExitOnError)
	controlling := fs.Bool("controlling", false, "take the controlling role")
	fs.Parse(args)
	a, err := ice.NewAgent(&ice.AgentConfig{
		NetworkTypes:    []ice.NetworkType{ice.NetworkTypeUDP4},
		IncludeLoopback: true,
		InterfaceFilter: func(name string) bool { return name == "lo" },
	})
	if err != nil {
		return err
	}
	defer a.Close()
	var mu sync.Mutex
	out := func(s string) {
		mu.Lock()
		fmt.Println(s)
		mu.Unlock()
	}
	a.OnCandidate(func(c ice.Candidate) {
		if c == nil {
			out("END")
			return
		}
		out("CAND " + c.Marshal())
	})
	u, p, _ := a.GetLocalUserCredentials()
	out("CRED " + u + " " + p)
	if err := a.GatherCandidates(); err != nil {
		return err
	}
	creds := make(chan [2]string, 1)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "CRED "):
				f := strings.Fields(line)
				creds <- [2]string{f[1], f[2]}
			case strings.HasPrefix(line, "CAND "):
				c, err := ice.UnmarshalCandidate(strings.TrimPrefix(line[5:], "candidate:"))
				if err == nil {
					a.AddRemoteCandidate(c)
				} else {
					fmt.Fprintln(os.Stderr, "bad candidate:", err)
				}
			}
		}
		os.Exit(0)
	}()
	cr := <-creds
	var conn *ice.Conn
	if *controlling {
		conn, err = a.Dial(context.Background(), cr[0], cr[1])
	} else {
		conn, err = a.Accept(context.Background(), cr[0], cr[1])
	}
	if err != nil {
		return err
	}
	out("CONNECTED")
	buf := make([]byte, 1500)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return err
		}
		conn.Write(buf[:n])
	}
}
