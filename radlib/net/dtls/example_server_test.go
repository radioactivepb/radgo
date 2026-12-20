package dtls_test

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"time"

	"git.radon.win/radon/radgo/radlib/net/dtls"
)

// Name a negotiated cipher suite for logs.
func ExampleCipherSuiteName() {
	fmt.Println(dtls.CipherSuiteName(dtls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256))
	// Output: TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256
}

// Echo datagrams as a DTLS server. The UDP socket is "connected" to one peer
// here (for example by an ICE agent); read with a buffer of at least 16384
// bytes.
func ExampleServer() {
	cert := selfSigned()
	pc, err := net.Dial("udp", "198.51.100.10:5000") // stands in for the peer's datagram conn
	if err != nil {
		fmt.Println(err)
		return
	}
	conn := dtls.Server(pc, &dtls.Config{
		Certificates:       []tls.Certificate{cert},
		InsecureSkipVerify: true, // verify the SDP fingerprint instead, as in ExampleClient
		RetransmitInterval: 500 * time.Millisecond,
	})
	defer conn.Close()
	if err := conn.Handshake(); err != nil {
		fmt.Println(err)
		return
	}
	buf := make([]byte, 16384)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return
		}
		conn.Write(buf[:n])
	}
}

// Bound the handshake with a context and recognise the failures.
func ExampleConn_HandshakeContext() {
	pc, err := net.Dial("udp", "198.51.100.10:5000")
	if err != nil {
		fmt.Println(err)
		return
	}
	conn := dtls.Client(pc, &dtls.Config{ServerName: "peer.example"})
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = conn.HandshakeContext(ctx)
	var alert *dtls.Alert
	switch {
	case errors.Is(err, dtls.ErrHandshakeTimeout):
		fmt.Println("peer did not answer")
	case errors.As(err, &alert):
		fmt.Println("peer sent alert", alert.Description, "fatal:", alert.Fatal)
	case err != nil:
		fmt.Println(err)
	}
}
