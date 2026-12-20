package http3

import (
	"bufio"
	"bytes"
	"testing"

	"git.radon.win/radon/radlib-go/v2/net/qpack"
)

// TestB4InterimResponsesCapped: a server cannot grow client memory without
// bound by sending 1xx responses forever (#308).
func TestB4InterimResponsesCapped(t *testing.T) {
	early := appendFrame(nil, frameHeaders, qpack.AppendFieldSection(nil, []HeaderField{{Name: ":status", Value: "103"}, {Name: "link", Value: "</a.css>; rel=preload"}}))
	final := appendFrame(nil, frameHeaders, qpack.AppendFieldSection(nil, []HeaderField{{Name: ":status", Value: "200"}}))

	ok := append(bytes.Repeat(early, 3), final...)
	resp, err := readResponseHead(bufio.NewReader(bytes.NewReader(ok)))
	if err != nil || resp.Status != 200 || len(resp.Interim) != 3 {
		t.Fatalf("3 interim: resp %+v, err %v", resp, err)
	}

	flood := append(bytes.Repeat(early, 10000), final...)
	if resp, err := readResponseHead(bufio.NewReader(bytes.NewReader(flood))); err == nil {
		t.Errorf("10000 interim responses accepted (%d kept)", len(resp.Interim))
	}

	big := appendFrame(nil, frameHeaders, qpack.AppendFieldSection(nil, []HeaderField{{Name: ":status", Value: "103"}, {Name: "x", Value: string(make([]byte, 300<<10))}}))
	flood = append(bytes.Repeat(big, 5), final...)
	if _, err := readResponseHead(bufio.NewReader(bytes.NewReader(flood))); err == nil {
		t.Errorf("1.5 MiB of interim fields accepted")
	}
}
