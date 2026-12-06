package ssh

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
)

// Agent talks to an ssh-agent over its socket.
type Agent struct {
	mu   sync.Mutex
	conn net.Conn
}

// DialAgent connects to the agent socket (usually $SSH_AUTH_SOCK).
func DialAgent(sock string) (*Agent, error) {
	c, err := net.Dial("unix", sock)
	if err != nil {
		return nil, err
	}
	return &Agent{conn: c}, nil
}

// Close closes the agent connection.
func (a *Agent) Close() error { return a.conn.Close() }

func (a *Agent) call(req []byte) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	msg := binary.BigEndian.AppendUint32(nil, uint32(len(req)))
	if _, err := a.conn.Write(append(msg, req...)); err != nil {
		return nil, err
	}
	var lb [4]byte
	if _, err := io.ReadFull(a.conn, lb[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(lb[:])
	if n == 0 || n > 256<<10 {
		return nil, errors.New("ssh: invalid agent response")
	}
	resp := make([]byte, n)
	if _, err := io.ReadFull(a.conn, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// Signers lists the agent's keys as signers.
func (a *Agent) Signers() ([]Signer, error) {
	resp, err := a.call([]byte{11})
	if err != nil {
		return nil, err
	}
	if resp[0] != 12 {
		return nil, errors.New("ssh: agent refused to list keys")
	}
	r := &rd{b: resp[1:]}
	n := r.u32()
	var out []Signer
	for i := uint32(0); i < n && r.err == nil; i++ {
		blob, _ := r.bytes(), r.str()
		if pub, err := ParsePublicKey(blob); err == nil {
			out = append(out, &agentSigner{a: a, pub: pub})
		}
	}
	return out, r.err
}

type agentSigner struct {
	a   *Agent
	pub PublicKey
}

func (s *agentSigner) PublicKey() PublicKey { return s.pub }

func (s *agentSigner) Sign(data []byte, algo string) ([]byte, error) {
	var flags uint32
	switch algo {
	case "rsa-sha2-256":
		flags = 2
	case "rsa-sha2-512":
		flags = 4
	}
	resp, err := s.a.call(buf{13}.bytes(s.pub.Marshal()).bytes(data).u32(flags))
	if err != nil {
		return nil, err
	}
	if resp[0] != 14 {
		return nil, errors.New("ssh: agent refused to sign")
	}
	r := &rd{b: resp[1:]}
	sig := r.bytes()
	return sig, r.err
}
