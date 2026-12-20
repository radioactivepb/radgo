package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/pion/dtls/v3"
	"github.com/pion/dtls/v3/pkg/crypto/selfsign"
)

func dtlsConfig(fs *flag.FlagSet, args []string) (*dtls.Config, error) {
	suite := fs.String("suite", "", "cipher suite name (default: all)")
	rsa := fs.Bool("rsa", false, "use an RSA certificate")
	fs.Parse(args)
	var cert tls.Certificate
	var err error
	if *rsa {
		cert, err = generateRSA()
	} else {
		cert, err = selfsign.GenerateSelfSigned()
	}
	if err != nil {
		return nil, err
	}
	cfg := &dtls.Config{
		Certificates:         []tls.Certificate{cert},
		InsecureSkipVerify:   true,
		ClientAuth:           dtls.RequireAnyClientCert,
		ExtendedMasterSecret: dtls.RequireExtendedMasterSecret,
		SRTPProtectionProfiles: []dtls.SRTPProtectionProfile{
			dtls.SRTP_AEAD_AES_128_GCM, dtls.SRTP_AES128_CM_HMAC_SHA1_80,
		},
	}
	if *suite != "" {
		id, ok := suiteIDs[*suite]
		if !ok {
			return nil, fmt.Errorf("unknown suite %s", *suite)
		}
		cfg.CipherSuites = []dtls.CipherSuiteID{id}
	}
	return cfg, nil
}

var suiteIDs = map[string]dtls.CipherSuiteID{
	"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256": dtls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	"TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384": dtls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256":   dtls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	"TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384":   dtls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
}

func echoLoop(c net.Conn) error {
	buf := make([]byte, 20000)
	for {
		n, err := c.Read(buf)
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(buf[:n])) == "quit" {
			return nil
		}
		if _, err := c.Write(buf[:n]); err != nil {
			return err
		}
	}
}

// dtlsServer listens on 127.0.0.1, prints READY <addr>, then echoes.
func dtlsServer(args []string) error {
	cfg, err := dtlsConfig(flag.NewFlagSet("dtls-server", flag.ExitOnError), args)
	if err != nil {
		return err
	}
	ln, err := dtls.Listen("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}, cfg)
	if err != nil {
		return err
	}
	defer ln.Close()
	fmt.Println("READY", ln.Addr())
	c, err := ln.Accept()
	if err != nil {
		return err
	}
	dc := c.(*dtls.Conn)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := dc.HandshakeContext(ctx); err != nil {
		return err
	}
	printState(dc)
	return echoLoop(dc)
}

// dtlsClient dials the address in args, then echoes.
func dtlsClient(args []string) error {
	fs := flag.NewFlagSet("dtls-client", flag.ExitOnError)
	addr := fs.String("addr", "", "server address")
	cfg, err := dtlsConfig(fs, args)
	if err != nil {
		return err
	}
	raddr, err := net.ResolveUDPAddr("udp", *addr)
	if err != nil {
		return err
	}
	c, err := dtls.Dial("udp", raddr, cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := c.HandshakeContext(ctx); err != nil {
		return err
	}
	printState(c)
	return echoLoop(c)
}

func printState(c *dtls.Conn) {
	st, _ := c.ConnectionState()
	prof, _ := c.SelectedSRTPProtectionProfile()
	key, _ := st.ExportKeyingMaterial("EXTRACTOR-dtls_srtp", nil, 16)
	fmt.Printf("STATE srtp=%d ekm=%x\n", prof, key)
	os.Stdout.Sync()
}
