package ice

import (
	"errors"
	"fmt"
	"hash/crc32"
	"net/netip"
	"strconv"
	"strings"
)

// CandidateType is the kind of a candidate.
type CandidateType int

// Candidate types, in RFC 8445 type-preference order (highest first).
const (
	Host CandidateType = iota
	PeerReflexive
	ServerReflexive
	Relay
)

// String returns the CandidateType as readable text.
func (t CandidateType) String() string {
	switch t {
	case Host:
		return "host"
	case PeerReflexive:
		return "prflx"
	case ServerReflexive:
		return "srflx"
	case Relay:
		return "relay"
	}
	return "unknown"
}

// typePreference values recommended by RFC 8445 section 5.1.2.2.
func (t CandidateType) preference() uint32 {
	switch t {
	case Host:
		return 126
	case PeerReflexive:
		return 110
	case ServerReflexive:
		return 100
	}
	return 0
}

// Candidate is an ICE candidate as carried in SDP "a=candidate" lines and
// in RTCIceCandidate.candidate.
type Candidate struct {
	Foundation string
	// Component is 1 (RTP, or everything with rtcp-mux/BUNDLE) or 2.
	Component int
	// Protocol is "udp". TCP candidates (RFC 6544) are parsed but never
	// paired.
	Protocol string
	Priority uint32
	// Address is an IP address or, for mDNS candidates, a ".local" name.
	Address string
	Port    int
	Type    CandidateType
	// RelatedAddress and RelatedPort are the base (raddr/rport) of
	// reflexive and relay candidates.
	RelatedAddress string
	RelatedPort    int
	// TCPType is "active", "passive" or "so" for TCP candidates.
	TCPType string
	// Extensions are the remaining name/value pairs ("generation 0",
	// "ufrag abc", "network-id 1"), in order.
	Extensions [][2]string
}

// ErrBadCandidate reports a candidate line that cannot be parsed.
var ErrBadCandidate = errors.New("ice: malformed candidate")

// ParseCandidate parses a candidate attribute. It accepts "a=candidate:...",
// "candidate:..." and the bare value.
func ParseCandidate(s string) (Candidate, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "a=")
	s = strings.TrimPrefix(s, "candidate:")
	f := strings.Fields(s)
	if len(f) < 8 || f[6] != "typ" {
		return Candidate{}, ErrBadCandidate
	}
	var c Candidate
	c.Foundation = f[0]
	comp, err := strconv.Atoi(f[1])
	if err != nil || comp < 1 || comp > 256 {
		return Candidate{}, ErrBadCandidate
	}
	c.Component = comp
	c.Protocol = strings.ToLower(f[2])
	prio, err := strconv.ParseUint(f[3], 10, 32)
	if err != nil {
		return Candidate{}, ErrBadCandidate
	}
	c.Priority = uint32(prio)
	c.Address = f[4]
	port, err := strconv.Atoi(f[5])
	if err != nil || port < 0 || port > 65535 {
		return Candidate{}, ErrBadCandidate
	}
	c.Port = port
	switch f[7] {
	case "host":
		c.Type = Host
	case "srflx":
		c.Type = ServerReflexive
	case "prflx":
		c.Type = PeerReflexive
	case "relay":
		c.Type = Relay
	default:
		return Candidate{}, ErrBadCandidate
	}
	rest := f[8:]
	for len(rest) >= 2 {
		k, v := rest[0], rest[1]
		rest = rest[2:]
		switch k {
		case "raddr":
			c.RelatedAddress = v
		case "rport":
			p, err := strconv.Atoi(v)
			if err != nil || p < 0 || p > 65535 {
				return Candidate{}, ErrBadCandidate
			}
			c.RelatedPort = p
		case "tcptype":
			c.TCPType = v
		default:
			c.Extensions = append(c.Extensions, [2]string{k, v})
		}
	}
	if len(rest) != 0 {
		return Candidate{}, ErrBadCandidate
	}
	return c, nil
}

// String returns the candidate in SDP form, starting with "candidate:".
func (c Candidate) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "candidate:%s %d %s %d %s %d typ %s", c.Foundation, c.Component,
		c.Protocol, c.Priority, c.Address, c.Port, c.Type)
	if c.RelatedAddress != "" {
		fmt.Fprintf(&b, " raddr %s rport %d", c.RelatedAddress, c.RelatedPort)
	}
	if c.TCPType != "" {
		fmt.Fprintf(&b, " tcptype %s", c.TCPType)
	}
	for _, e := range c.Extensions {
		fmt.Fprintf(&b, " %s %s", e[0], e[1])
	}
	return b.String()
}

// Extension returns the value of a candidate extension such as "ufrag".
func (c Candidate) Extension(name string) (string, bool) {
	for _, e := range c.Extensions {
		if e[0] == name {
			return e[1], true
		}
	}
	return "", false
}

// IsMDNS reports whether Address is an mDNS name.
func (c Candidate) IsMDNS() bool { return strings.HasSuffix(strings.ToLower(c.Address), ".local") }

// AddrPort returns the candidate's transport address when Address is an IP.
func (c Candidate) AddrPort() (netip.AddrPort, bool) {
	a, err := netip.ParseAddr(c.Address)
	if err != nil {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(a.Unmap(), uint16(c.Port)), true
}

// Priority computes a candidate priority (RFC 8445 section 5.1.2.1).
// localPref distinguishes candidates of the same type (65535 is highest).
func Priority(t CandidateType, localPref uint16, component int) uint32 {
	return t.preference()<<24 | uint32(localPref)<<8 | uint32(256-component)
}

// foundation derives a foundation from type, base IP and server, as RFC
// 8445 section 5.1.1.3 requires: equal for candidates that share all three.
func foundation(t CandidateType, base netip.Addr, server string) string {
	h := crc32.ChecksumIEEE([]byte(t.String() + "|" + base.String() + "|" + server))
	return strconv.FormatUint(uint64(h), 10)
}

// pairPriority is RFC 8445 section 6.1.2.3.
func pairPriority(controlling bool, local, remote uint32) uint64 {
	g, d := uint64(local), uint64(remote)
	if !controlling {
		g, d = d, g
	}
	var x uint64
	if g > d {
		x = 1
	}
	return min(g, d)<<32 | max(g, d)*2 | x
}
