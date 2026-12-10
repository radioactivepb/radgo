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
		"Marshal":                  func() error { _, err := Marshal(1); return err },
		"EncOptions.Append":        func() error { _, err := EncOptions{}.Append(nil, 1); return err },
		"Unmarshal":                func() error { return Unmarshal([]byte{0xc0}, &v) },
		"UnmarshalFirst":           func() error { _, err := DecOptions{}.UnmarshalFirst([]byte{0xc0}, &v); return err },
		"Encoder.Encode":           func() error { return NewEncoder(new(bytes.Buffer)).Encode(1) },
		"Decoder.Decode":           func() error { return NewDecoder(bytes.NewReader([]byte{0xc0})).Decode(&v) },
		"Writer.Flush":             func() error { return w.Flush() },
		"Writer.WriteNil":          func() error { return w.WriteNil() },
		"Writer.WriteInt":          func() error { return w.WriteInt(1) },
		"Writer.WriteString":       func() error { return w.WriteString("a") },
		"Writer.WriteTime":         func() error { return w.WriteTime(time.Unix(0, 0)) },
		"Reader.PeekType":          func() error { _, err := r.PeekType(); return err },
		"Reader.Next":              func() error { _, err := r.Next(); return err },
		"Reader.Skip":              func() error { return r.Skip() },
		"Reader.ReadNil":           func() error { return r.ReadNil() },
		"Reader.ReadInt":           func() error { _, err := r.ReadInt(); return err },
		"Reader.ReadString":        func() error { _, err := r.ReadString(); return err },
		"Reader.ReadExtHeader":     func() error { _, _, err := r.ReadExtHeader(); return err },
		"Reader.ReadRaw":           func() error { _, err := r.ReadRaw(nil); return err },
		"Reader.ReadBool":          func() error { _, err := r.ReadBool(); return err },
		"Reader.ReadUint":          func() error { _, err := r.ReadUint(); return err },
		"Reader.ReadFloat64":       func() error { _, err := r.ReadFloat64(); return err },
		"Reader.ReadFloat32":       func() error { _, err := r.ReadFloat32(); return err },
		"Reader.ReadStringBytes":   func() error { _, err := r.ReadStringBytes(nil); return err },
		"Reader.ReadBytes":         func() error { _, err := r.ReadBytes(nil); return err },
		"Reader.ReadArrayHeader":   func() error { _, err := r.ReadArrayHeader(); return err },
		"Reader.ReadMapHeader":     func() error { _, err := r.ReadMapHeader(); return err },
		"Reader.ReadExtData":       func() error { _, err := r.ReadExtData(nil, 1); return err },
		"Reader.ReadTime":          func() error { _, err := r.ReadTime(); return err },
		"Writer.WriteBool":         func() error { return w.WriteBool(true) },
		"Writer.WriteUint":         func() error { return w.WriteUint(1) },
		"Writer.WriteFloat32":      func() error { return w.WriteFloat32(1) },
		"Writer.WriteFloat64":      func() error { return w.WriteFloat64(1) },
		"Writer.WriteStringBytes":  func() error { return w.WriteStringBytes([]byte("a")) },
		"Writer.WriteBytes":        func() error { return w.WriteBytes([]byte("a")) },
		"Writer.WriteArrayHeader":  func() error { return w.WriteArrayHeader(1) },
		"Writer.WriteMapHeader":    func() error { return w.WriteMapHeader(1) },
		"Writer.WriteStringHeader": func() error { return w.WriteStringHeader(1) },
		"Writer.WriteBinHeader":    func() error { return w.WriteBinHeader(1) },
		"Writer.WriteExtHeader":    func() error { return w.WriteExtHeader(1, 1) },
		"Writer.WriteExt":          func() error { return w.WriteExt(1, []byte{0}) },
		"Writer.WriteRaw":          func() error { return w.WriteRaw([]byte{0xc0}) },
		"EncOptions.Marshal":       func() error { _, err := EncOptions{}.Marshal(1); return err },
		"DecOptions.Unmarshal":     func() error { return DecOptions{}.Unmarshal([]byte{0xc0}, &v) },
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
		if r := recover(); r != unimplemented {
			t.Fatalf("panic = %v, want %q", r, unimplemented)
		}
	}()
	f()
}
