package msgpack

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

// TestStubsFailLoudly checks that every unimplemented function either
// panics or returns an error matching errors.ErrUnsupported, so that no
// stub can silently drop data. Remove a case when its function is written.
func TestStubsFailLoudly(t *testing.T) {
	panics := map[string]func(){
		"Valid":              func() { Valid([]byte{0xc0}) },
		"Reader.IsNil":       func() { NewReader(bytes.NewReader([]byte{0xc0})).IsNil() },
		"Reader.Reset":       func() { NewReader(nil).Reset(bytes.NewReader(nil)) },
		"Reader.ResetBytes":  func() { NewReader(nil).ResetBytes([]byte{0xc0}) },
		"Writer.Reset":       func() { NewWriter(nil).Reset(new(bytes.Buffer)) },
		"AppendInt":          func() { AppendInt(nil, 1) },
		"AppendUint":         func() { AppendUint(nil, 1) },
		"AppendFloat32":      func() { AppendFloat32(nil, 1) },
		"AppendFloat64":      func() { AppendFloat64(nil, 1) },
		"AppendString":       func() { AppendString(nil, "a") },
		"AppendStringBytes":  func() { AppendStringBytes(nil, []byte("a")) },
		"AppendBytes":        func() { AppendBytes(nil, []byte("a")) },
		"AppendArrayHeader":  func() { AppendArrayHeader(nil, 1) },
		"AppendMapHeader":    func() { AppendMapHeader(nil, 1) },
		"AppendStringHeader": func() { AppendStringHeader(nil, 1) },
		"AppendBinHeader":    func() { AppendBinHeader(nil, 1) },
		"AppendExtHeader":    func() { AppendExtHeader(nil, 1, 1) },
		"AppendExt":          func() { AppendExt(nil, 1, []byte{0}) },
		"AppendTime":         func() { AppendTime(nil, time.Unix(0, 0)) },
	}
	for name, f := range panics {
		t.Run(name, func(t *testing.T) { mustPanic(t, f) })
	}

	var v any
	r := NewReader(bytes.NewReader([]byte{0xc0}))
	w := NewWriter(new(bytes.Buffer))
	errs := map[string]func() error{
		"Marshal":              func() error { _, err := Marshal(1); return err },
		"EncOptions.Append":    func() error { _, err := EncOptions{}.Append(nil, 1); return err },
		"Unmarshal":            func() error { return Unmarshal([]byte{0xc0}, &v) },
		"UnmarshalFirst":       func() error { _, err := DecOptions{}.UnmarshalFirst([]byte{0xc0}, &v); return err },
		"Encoder.Encode":       func() error { return NewEncoder(new(bytes.Buffer)).Encode(1) },
		"Decoder.Decode":       func() error { return NewDecoder(bytes.NewReader([]byte{0xc0})).Decode(&v) },
		"Writer.Flush":         func() error { return w.Flush() },
		"Writer.WriteNil":      func() error { return w.WriteNil() },
		"Writer.WriteInt":      func() error { return w.WriteInt(1) },
		"Writer.WriteString":   func() error { return w.WriteString("a") },
		"Writer.WriteTime":     func() error { return w.WriteTime(time.Unix(0, 0)) },
		"Reader.PeekType":      func() error { _, err := r.PeekType(); return err },
		"Reader.Next":          func() error { _, err := r.Next(); return err },
		"Reader.Skip":          func() error { return r.Skip() },
		"Reader.ReadNil":       func() error { return r.ReadNil() },
		"Reader.ReadInt":       func() error { _, err := r.ReadInt(); return err },
		"Reader.ReadString":    func() error { _, err := r.ReadString(); return err },
		"Reader.ReadExtHeader": func() error { _, _, err := r.ReadExtHeader(); return err },
		"Reader.ReadRaw":       func() error { _, err := r.ReadRaw(nil); return err },
	}
	for name, f := range errs {
		t.Run(name, func(t *testing.T) {
			if err := f(); !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("err = %v, want one matching errors.ErrUnsupported", err)
			}
		})
	}
}

func mustPanic(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("did not panic")
		}
	}()
	f()
}
