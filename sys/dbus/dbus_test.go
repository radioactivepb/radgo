package dbus

import (
	"encoding/binary"
	"testing"
)

func TestBusAddress(t *testing.T) {
	for in, want := range map[string]string{
		"unix:path=/run/user/1000/bus":       "/run/user/1000/bus",
		"unix:abstract=/tmp/dbus-x,guid=abc": "@/tmp/dbus-x",
		"tcp:host=x;unix:path=/a%20b":        "/a b",
	} {
		t.Setenv("DBUS_SESSION_BUS_ADDRESS", in)
		if _, got, err := SessionBusAddress(); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", in, got, err, want)
		}
	}
}

// Variants decode in both byte orders, nested ones to their innermost
// value, and short data is an error rather than a panic.
func TestDecodeVariant(t *testing.T) {
	var m Msg
	m.Sig("v")
	m.Sig("u")
	m.U32(2)
	d := &Decoder{b: m.b, bo: binary.LittleEndian}
	if v, err := d.Variant(); err != nil || v != uint32(2) {
		t.Errorf("nested: %v %v", v, err)
	}

	be := []byte{1, 's', 0, 0, 0, 0, 0, 2, 'h', 'i', 0}
	d = &Decoder{b: be, bo: binary.BigEndian}
	if v, err := d.Variant(); err != nil || v != "hi" {
		t.Errorf("big endian: %v %v", v, err)
	}

	for n := range len(m.b) {
		d := &Decoder{b: m.b[:n], bo: binary.LittleEndian}
		if _, err := d.Variant(); err == nil {
			t.Errorf("%d bytes decoded", n)
		}
	}
	d = &Decoder{b: []byte{2, 'a', 's', 0}, bo: binary.LittleEndian}
	if _, err := d.Variant(); err == nil {
		t.Error("array variant without its length accepted")
	}
}
