package sftp_test

import (
	"fmt"
	"net"
	"os"

	"git.radon.win/radon/radlib-go/v2/net/sftp"
	"git.radon.win/radon/radlib-go/v2/net/ssh"
)

// SFTP runs over an SSH session's "sftp" subsystem (or any byte stream).
func Example() {
	conn, err := net.Dial("tcp", "example.org:22")
	if err != nil {
		panic(err)
	}
	client, err := ssh.NewClient(conn, "example.org:22", &ssh.ClientConfig{
		User:            "alice",
		Auth:            []ssh.AuthMethod{ssh.Password(os.Getenv("SFTP_PASSWORD"))},
		HostKeyCallback: func(string, net.Addr, ssh.PublicKey) error { return nil }, // check it with ssh.KnownHosts in real code
	})
	if err != nil {
		panic(err)
	}
	ch, err := client.OpenSession()
	if err != nil {
		panic(err)
	}
	if err := ch.Subsystem("sftp"); err != nil {
		panic(err)
	}
	s, err := sftp.NewClient(ch)
	if err != nil {
		panic(err)
	}
	defer s.Close()

	h, err := s.Open("notes.txt", sftp.FlagRead, nil)
	if err != nil {
		panic(err)
	}
	defer s.CloseHandle(h)
	s.Download(h, 0, -1, os.Stdout) // the whole file
	fmt.Println()
}
