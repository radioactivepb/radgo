package elevate

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

func raw(body string) []byte {
	b := make([]byte, 4, 4+len(body))
	binary.BigEndian.PutUint32(b, uint32(len(body)))
	return append(b, body...)
}

func TestFrameRoundTrip(t *testing.T) {
	for _, f := range []*frame{
		{Kind: kindHello, Version: protocolVersion, PID: 7},
		{Kind: kindCall, ID: 1, Cmd: "x", Args: []byte(`{"a":1}`)},
		{Kind: kindProgress, ID: 1, Done: 5, Total: 10},
		{Kind: kindResult, ID: 1, Value: []byte(`"ok"`)},
		{Kind: kindResult, ID: 2, Error: "no"},
	} {
		var buf bytes.Buffer
		if err := writeFrame(&buf, f, DefaultMaxMessage); err != nil {
			t.Fatal(err)
		}
		g, err := readFrame(&buf, DefaultMaxMessage)
		if err != nil {
			t.Fatalf("%+v: %v", f, err)
		}
		if g.Kind != f.Kind || g.ID != f.ID || g.Cmd != f.Cmd || string(g.Args) != string(f.Args) || g.Error != f.Error {
			t.Errorf("round trip: %+v -> %+v", f, g)
		}
	}
}

func TestFrameRefused(t *testing.T) {
	tests := map[string][]byte{
		"empty frame (M8)":       raw(""),
		"not JSON":               raw("hello"),
		"null":                   raw("null"),
		"array":                  raw(`[1]`),
		"unknown field":          raw(`{"kind":"call","id":1,"cmd":"x","evil":1}`),
		"other-case field":       raw(`{"KIND":"call","Id":1,"CMD":"x"}`),
		"repeated field":         raw(`{"kind":"call","id":1,"cmd":"y","cmd":"x"}`),
		"repeated, escaped":      raw(`{"kind":"call","id":1,"cmd":"y","c\u006dd":"x"}`),
		"trailing data":          raw(`{"kind":"call","id":1,"cmd":"x"} {}`),
		"unknown kind":           raw(`{"kind":"exec","id":1}`),
		"hello other version":    raw(`{"kind":"hello","version":2,"pid":1}`),
		"hello without version":  raw(`{"kind":"hello","pid":1}`),
		"hello other case":       raw(`{"kind":"hello","version":1,"pid":1,"EUID":0}`),
		"hello other case new":   raw(`{"kind":"hello","version":1,"pid":1,"new":1,"Pid":2}`),
		"hello repeated new":     raw(`{"kind":"hello","version":1,"pid":1,"new":1,"new":2}`),
		"hello hidden":           raw(`{"kind":"call","kind":"hello","version":1,"pid":1,"new":1}`),
		"unknown in result":      raw(`{"kind":"result","id":1,"new":1}`),
		"hello without pid":      raw(`{"kind":"hello","version":1}`),
		"call without id":        raw(`{"kind":"call","cmd":"x"}`),
		"call without cmd":       raw(`{"kind":"call","id":1}`),
		"negative progress":      raw(`{"kind":"progress","id":1,"done":-1}`),
		"result value and error": raw(`{"kind":"result","id":1,"value":1,"error":"x"}`),
		"short body":             raw(`{"kind":"call"}`)[:8],
		"short length":           {0, 0},
	}
	for name, b := range tests {
		_, err := readFrame(bytes.NewReader(b), DefaultMaxMessage)
		if !errors.Is(err, errProtocol) {
			t.Errorf("%s: %v", name, err)
		}
	}
	big := make([]byte, 4)
	binary.BigEndian.PutUint32(big, DefaultMaxMessage+1)
	if _, err := readFrame(bytes.NewReader(big), DefaultMaxMessage); err != ErrTooLarge {
		t.Errorf("over the limit: %v", err)
	}
	if _, err := readFrame(bytes.NewReader(nil), DefaultMaxMessage); err != io.EOF {
		t.Errorf("clean end: %v", err)
	}
	if err := writeFrame(io.Discard, &frame{Kind: kindCall, ID: 1, Cmd: string(make([]byte, 100))}, 50); err != ErrTooLarge {
		t.Errorf("writing over the limit: %v", err)
	}
}

// TestHelloLater: what a helper built with a later version may say.
func TestHelloLater(t *testing.T) {
	h, err := handshake(bytes.NewReader(raw(`{"features":["x",{"y":1}],"kind":"hello","version":1,"pid":7,"max":9,"":null}`)), nopCloser{io.Discard}, DefaultMaxMessage, nil)
	if err != nil || h.pid != 7 || h.peer != 9 {
		t.Errorf("a hello with new fields: %+v, %v", h, err)
	}
	for _, b := range []string{
		`{"kind":"hello","version":2,"pid":7}`,
		`{"kind":"hello","version":2,"pid":7,"new":1}`,
		`{"kind":"hello","version":2,"pid":"not a number"}`,
	} {
		_, err := handshake(bytes.NewReader(raw(b)), nopCloser{io.Discard}, DefaultMaxMessage, nil)
		if !errors.Is(err, ErrVersion) || !errors.Is(err, errProtocol) {
			t.Errorf("%s: %v, want ErrVersion", b, err)
		}
	}
	for _, b := range []string{`{"kind":"hello","version":1}`, `{"kind":"hello","pid":1}`, `{"kind":"call","version":2,"id":1,"cmd":"x","new":1}`} {
		if _, err := readFrame(bytes.NewReader(raw(b)), DefaultMaxMessage); err == nil || errors.Is(err, ErrVersion) {
			t.Errorf("%s: %v, want an error other than ErrVersion", b, err)
		}
	}
}

// FuzzReadFrame: the helper's side reading what the caller sends.
func FuzzReadFrame(f *testing.F) {
	f.Add(raw(`{"kind":"call","id":1,"cmd":"x","args":{"a":[1,2]}}`))
	f.Add(raw(`{"kind":"hello","version":1,"pid":3}`))
	f.Add(raw(`{"kind":"hello","version":1,"pid":3,"new":[1]}`))
	f.Add(raw(""))
	f.Add([]byte{0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, b []byte) {
		fr, err := readFrame(bytes.NewReader(b), 1024)
		if err != nil {
			return
		}
		if err := fr.check(); err != nil {
			t.Fatalf("accepted a frame that fails check: %v", err)
		}
		var buf bytes.Buffer
		if err := writeFrame(&buf, fr, 4096); err != nil {
			t.Fatalf("re-encoding: %v", err)
		}
	})
}

// FuzzClient: the caller's side reading what the helper sends (SR0 M8:
// both directions).
func FuzzClient(f *testing.F) {
	hello := raw(`{"kind":"hello","version":1,"pid":3}`)
	f.Add(append(append([]byte{}, hello...), raw(`{"kind":"result","id":1,"value":"ok"}`)...))
	f.Add(append(append([]byte{}, hello...), raw(`{"kind":"progress","id":1,"done":1,"total":2}`)...))
	f.Add(append(append([]byte{}, hello...), raw(`{"kind":"result","id":9,"error":"\u001b[31mx"}`)...))
	f.Add([]byte{0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		h, err := handshake(bytes.NewReader(b), nopCloser{io.Discard}, 1024, nil)
		if err != nil {
			return
		}
		defer h.Close()
		var reply any
		err = h.Call(t.Context(), "x", nil, &reply, func(done, total int64) {})
		var re *RemoteError
		if errors.As(err, &re) {
			for _, r := range re.Msg {
				if isControl(r) {
					t.Fatalf("control character in RemoteError: %q", re.Msg)
				}
			}
		}
	})
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }
