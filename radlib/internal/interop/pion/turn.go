package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"

	"github.com/pion/turn/v4"
)

// turnServer runs a TURN server on 127.0.0.1 (UDP and TCP on the same
// port) with user "user", password "pass", realm "radlib".
func turnServer(args []string) error {
	fs := flag.NewFlagSet("turnserver", flag.ExitOnError)
	fs.Parse(args)
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := udp.LocalAddr().(*net.UDPAddr).Port
	tcp, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	key := turn.GenerateAuthKey("user", "radlib", "pass")
	gen := &turn.RelayAddressGeneratorStatic{RelayAddress: net.ParseIP("127.0.0.1"), Address: "127.0.0.1"}
	s, err := turn.NewServer(turn.ServerConfig{
		Realm: "radlib",
		AuthHandler: func(username, realm string, src net.Addr) ([]byte, bool) {
			if username == "user" {
				return key, true
			}
			return nil, false
		},
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: udp, RelayAddressGenerator: gen}},
		ListenerConfigs:   []turn.ListenerConfig{{Listener: tcp, RelayAddressGenerator: gen}},
	})
	if err != nil {
		return err
	}
	defer s.Close()
	fmt.Printf("READY 127.0.0.1:%d\n", port)
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	go func() { os.Stdin.Read(make([]byte, 1)); c <- os.Interrupt }()
	<-c
	return nil
}
