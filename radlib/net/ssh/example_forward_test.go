package ssh_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"git.radon.win/radon/radgo/radlib/net/socks"
	"git.radon.win/radon/radgo/radlib/net/ssh"
)

// Reach a database that only the server can see, as "ssh -L" does.
func ExampleClient_Dial() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	kh, err := ssh.LoadKnownHosts(filepath.Join(os.Getenv("HOME"), ".ssh", "known_hosts"))
	if err != nil {
		fmt.Println(err)
		return
	}
	client, err := ssh.Dial(ctx, "tcp", "bastion.example.com:22", &ssh.ClientConfig{
		User:            "me",
		Auth:            []ssh.AuthMethod{ssh.Password("secret")},
		HostKeyCallback: kh.HostKeyCallback(),
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer client.Close()
	conn, err := client.Dial(ctx, "tcp", "db.internal:5432")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer conn.Close()
	// Use conn like any TCP connection, for example with a database
	// driver's dialer hook.
	fmt.Fprintf(conn, "hello\n")
}

// Connect to a host from ~/.ssh/config, through its ProxyJump hosts.
func ExampleDialHost() {
	home, _ := os.UserHomeDir()
	conf, err := ssh.LoadConfig(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		fmt.Println(err)
		return
	}
	kh, err := ssh.LoadKnownHosts(filepath.Join(home, ".ssh", "known_hosts"))
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client, err := ssh.DialHost(ctx, conf, "prod-db", func(h ssh.HostConfig) (*ssh.ClientConfig, error) {
		var signers []ssh.Signer
		for _, f := range h.IdentityFiles {
			pem, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			if s, err := ssh.ParsePrivateKey(pem, nil); err == nil {
				signers = append(signers, s)
			}
		}
		user := h.User
		if user == "" {
			user = os.Getenv("USER")
		}
		return &ssh.ClientConfig{User: user, Auth: []ssh.AuthMethod{ssh.PublicKeys(signers...)}, HostKeyCallback: kh.HostKeyCallback()}, nil
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer client.Close()
	fmt.Println(client.Info().ServerVersion)
}

// Forward port 8080 on the server back to a local web server ("ssh -R"),
// and serve a SOCKS5 proxy through the server ("ssh -D").
func ExampleClient_Listen() {
	var client *ssh.Client // connected as in the Dial example
	ctx := context.Background()
	ln, err := client.Listen(ctx, "tcp", "localhost:8080")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer ln.Close()
	go func() {
		for {
			remote, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer remote.Close()
				local, err := net.Dial("tcp", "127.0.0.1:3000")
				if err != nil {
					return
				}
				defer local.Close()
				go io.Copy(local, remote)
				io.Copy(remote, local)
			}()
		}
	}()

	socksLn, err := net.Listen("tcp", "127.0.0.1:1080")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer socksLn.Close()
	srv := &socks.Server{Dial: client.Dial}
	srv.Serve(socksLn)
}
