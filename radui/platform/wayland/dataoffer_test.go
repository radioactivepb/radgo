//go:build unix

package wayland

import (
	"fmt"
	"reflect"
	"syscall"
	"testing"
)

// TestDataOfferCallbacks checks that a drag offer's offer, source_actions
// and action events reach OnOffer, OnSourceActions and OnAction, set from
// OnDataOffer, after the fields are updated, and in wire order (#65).
func TestDataOfferCallbacks(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	client := fileConn(t, fds[0])
	server := fileConn(t, fds[1])
	defer server.Close()
	c := NewConn(client).conn
	defer c.Close()

	dev := &DataDevice{}
	c.Register(&dev.Proxy, dev)
	dev.ver = 3
	var log []string
	var offer *DataOffer
	dev.OnDataOffer = func(o *DataOffer) {
		offer = o
		o.OnOffer = func(mime string) {
			log = append(log, fmt.Sprintf("offer %s (%d known)", mime, len(o.Mimes)))
		}
		o.OnSourceActions = func(a uint32) {
			log = append(log, fmt.Sprintf("source_actions %d (field %d)", a, o.SourceActions))
		}
		o.OnAction = func(a uint32) {
			log = append(log, fmt.Sprintf("action %d (field %d)", a, o.Action))
		}
	}
	dev.OnEnter = func(_, _ uint32, _, _ Fixed, o *DataOffer) {
		log = append(log, fmt.Sprintf("enter %v", o == offer))
	}

	const oid = serverIDBase + 1
	str := func(s string) []byte { var e Encoder; e.String(s); return e.buf }
	u32 := func(v ...uint32) []byte {
		var b []byte
		for _, x := range v {
			b = order.AppendUint32(b, x)
		}
		return b
	}
	var batch []byte
	batch = append(batch, msg(dev.ID(), 0, u32(oid))...)             // data_offer
	batch = append(batch, msg(oid, 0, str("text/plain"))...)         // offer
	batch = append(batch, msg(oid, 1, u32(DndCopy|DndMove))...)      // source_actions
	batch = append(batch, msg(dev.ID(), 1, u32(9, 4, 0, 0, oid))...) // enter
	batch = append(batch, msg(oid, 2, u32(DndCopy))...)              // action
	batch = append(batch, msg(oid, 0, str("text/uri-list"))...)      // a late type
	batch = append(batch, msg(oid, 2, u32(DndAsk))...)               // action
	if _, err := server.Write(batch); err != nil {
		t.Fatal(err)
	}
	for len(log) < 6 {
		if err := c.Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"offer text/plain (1 known)",
		"source_actions 3 (field 3)",
		"enter true",
		"action 1 (field 1)",
		"offer text/uri-list (2 known)",
		"action 4 (field 4)",
	}
	if !reflect.DeepEqual(log, want) {
		t.Errorf("events:\n got %q\nwant %q", log, want)
	}
	if !offer.Has("text/uri-list") || offer.SourceActions != DndCopy|DndMove || offer.Action != DndAsk {
		t.Errorf("offer fields = %+v", *offer)
	}
}

// TestDataOfferNoCallbacks checks that the fields are still kept when no
// handler is set.
func TestDataOfferNoCallbacks(t *testing.T) {
	o := &DataOffer{}
	var e Encoder
	e.String("text/plain")
	if err := o.Dispatch(0, &Decoder{b: e.buf}); err != nil {
		t.Fatal(err)
	}
	if err := o.Dispatch(1, &Decoder{b: order.AppendUint32(nil, DndMove)}); err != nil {
		t.Fatal(err)
	}
	if err := o.Dispatch(2, &Decoder{b: order.AppendUint32(nil, DndMove)}); err != nil {
		t.Fatal(err)
	}
	if !o.Has("text/plain") || o.SourceActions != DndMove || o.Action != DndMove {
		t.Errorf("offer fields = %+v", *o)
	}
}
