package ssh_test

import (
	"crypto/ed25519"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/v2/net/ssh"
)

// Run a command on a server, with the user's agent keys and their
// known_hosts file.
func Example() {
	home, _ := os.UserHomeDir()
	known, err := ssh.LoadKnownHosts(filepath.Join(home, ".ssh", "known_hosts"))
	if err != nil {
		panic(err)
	}
	agent, err := ssh.DialAgent(os.Getenv("SSH_AUTH_SOCK"))
	if err != nil {
		panic(err)
	}
	defer agent.Close()
	signers, _ := agent.Signers()

	addr := "example.org:22"
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		panic(err)
	}
	client, err := ssh.NewClient(conn, addr, &ssh.ClientConfig{
		User:              "alice",
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signers...)},
		HostKeyCallback:   known.HostKeyCallback(),
		HostKeyAlgorithms: known.Algorithms("example.org", 22),
	})
	if err != nil {
		panic(err)
	}
	defer client.Close()

	s, err := client.OpenSession()
	if err != nil {
		panic(err)
	}
	s.Exec("uname -a")
	out := make([]byte, 4096)
	n, _ := s.Read(out)
	code, _ := s.Wait()
	fmt.Print(string(out[:n]), code)
}

// Keys print in the formats OpenSSH uses.
func ExampleFingerprintSHA256() {
	priv := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)) // a fixed key, for the example
	k, err := ssh.NewPublicKey(priv.Public())
	if err != nil {
		panic(err)
	}
	fmt.Println(ssh.MarshalAuthorizedKey(k))
	fmt.Println("SHA256:" + ssh.FingerprintSHA256(k)) // as ssh-keygen -l prints it
	fmt.Println(ssh.KnownHostsLine("example.org", 2222, k))
	// Output:
	// ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDtqJ7zOtqQtYqOo0CpvDXNlMhV3HeJDpjrASKGLWdop
	// SHA256:tAXFyTXI8xtDaujAEcwJslAYc9/6FKcUkd2Lw0xDhPo
	// [example.org]:2222 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDtqJ7zOtqQtYqOo0CpvDXNlMhV3HeJDpjrASKGLWdop
}
