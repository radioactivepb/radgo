package instance

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// File names on Unix are any bytes, and on Windows a name with half of a
// surrogate pair is not valid UTF-8 either: arguments and the working
// directory reach the running instance as they were.
func TestCallKeepsInvalidUTF8(t *testing.T) {
	const id = "org.example.Bytes"
	o := &Options{Dir: testDir(t)}
	inst, err := Lock(id, o)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	got := make(chan *Message, 1)
	go func() {
		for m := range inst.Messages() {
			got <- m
			m.Reply(m.Data)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 20*time.Second))
	defer cancel()
	for _, want := range []Message{
		{Args: []string{"/home/u/caf\xe9.txt"}, Dir: "/home/u/r\xe9sum\xe9s"},
		{Args: []string{"", "--open", "é\u2028\ufffd<&>", "\xff"}, Dir: "/valid/é"},
		{Args: []string{"valid"}, Dir: "/\xe9", ActivationToken: "tok", Data: []byte("\xff\x00")},
		{Args: []string{"half a pair: \xed\xa0\x80"}},
		{Args: []string{""}},
		{},
	} {
		reply, err := Call(ctx, id, o, want)
		if err != nil || string(reply) != string(want.Data) {
			t.Fatalf("%+q: reply %q, %v", want.Args, reply, err)
		}
		m := <-got
		if !slices.Equal(m.Args, want.Args) || m.Dir != want.Dir || m.ActivationToken != want.ActivationToken || string(m.Data) != string(want.Data) {
			t.Errorf("sent args %+q dir %+q, got args %+q dir %+q", want.Args, want.Dir, m.Args, m.Dir)
		}
	}
}

// oldMessage is Message as 0.3 sends and reads it, with encoding/json.
type oldMessage struct {
	Args            []string `json:"args,omitempty"`
	Dir             string   `json:"dir,omitempty"`
	ActivationToken string   `json:"token,omitempty"`
	Data            []byte   `json:"data,omitempty"`
}

// While a program is updated, a copy built with 0.3 may still run, or one
// may start: each reads the other's messages.
func TestMessageFormatOf03(t *testing.T) {
	old := oldMessage{Args: []string{"a.txt", "é"}, Dir: "/d", ActivationToken: "tok", Data: []byte{0, 255}}
	oldBytes, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	m, err := decodeMessage(oldBytes)
	if err != nil || !slices.Equal(m.Args, old.Args) || m.Dir != old.Dir || m.ActivationToken != old.ActivationToken || string(m.Data) != string(old.Data) {
		t.Errorf("0.3's message read as %+v, %v", m, err)
	}
	// Valid text is sent byte for byte as before.
	b, err := encodeMessage(Message{Args: old.Args, Dir: old.Dir, ActivationToken: old.ActivationToken, Data: old.Data})
	if err != nil || string(b) != string(oldBytes) {
		t.Errorf("sent %s, %v; 0.3 sends %s", b, err, oldBytes)
	}
	// Invalid text reaches 0.3 as it did before, with U+FFFD.
	b, err = encodeMessage(Message{Args: []string{"b.txt", "caf\xe9"}, Dir: "/r\xe9s"})
	if err != nil {
		t.Fatal(err)
	}
	var got oldMessage
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Args, []string{"b.txt", "caf\ufffd"}) || got.Dir != strings.ReplaceAll("/r\xe9s", "\xe9", "\ufffd") {
		t.Errorf("0.3 reads %+q in %+q", got.Args, got.Dir)
	}
}
