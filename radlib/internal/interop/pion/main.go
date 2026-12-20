// Command pion runs Pion (github.com/pion) as a reference peer for
// radlib-go's WebRTC interop tests. It is a separate module so the library
// never depends on Pion. Build it with `go build -o /tmp/pionpeer .` here
// and point the tests at it with RADLIB_PION=/tmp/pionpeer.
//
// Subcommands print one line "READY <info>" to stdout once listening.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: pion turnserver|dtls-server|dtls-client|webrtc ...")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "ice":
		err = iceAgent(os.Args[2:])
	case "dtls-server":
		err = dtlsServer(os.Args[2:])
	case "dtls-client":
		err = dtlsClient(os.Args[2:])
	case "srtp-vectors":
		err = srtpVectors(os.Args[2:])
	case "rtcp-vectors":
		err = rtcpVectors(os.Args[2:])
	case "twcc-decode":
		err = twccDecode(os.Args[2:])
	case "turnserver":
		err = turnServer(os.Args[2:])
	default:
		err = fmt.Errorf("unknown subcommand %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
