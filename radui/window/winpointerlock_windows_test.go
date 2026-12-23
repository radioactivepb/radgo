//go:build windows

package window

import (
	"encoding/binary"
	"testing"
)

func TestParseRawMouse(t *testing.T) {
	le := binary.LittleEndian
	raw := func(typ uint32, flags uint16, dx, dy int32) []byte {
		b := make([]byte, rawHeaderSize+24)
		le.PutUint32(b, typ)
		le.PutUint16(b[rawHeaderSize:], flags)
		le.PutUint32(b[rawHeaderSize+12:], uint32(dx))
		le.PutUint32(b[rawHeaderSize+16:], uint32(dy))
		return b
	}
	if dx, dy, ok := parseRawMouse(raw(rimTypeMouse, 0, 5, -3)); !ok || dx != 5 || dy != -3 {
		t.Errorf("relative mouse: %d,%d %v", dx, dy, ok)
	}
	if _, _, ok := parseRawMouse(raw(rimTypeMouse, mouseMoveAbsolute, 5, 3)); ok {
		t.Error("absolute motion taken")
	}
	if _, _, ok := parseRawMouse(raw(1, 0, 5, 3)); ok {
		t.Error("keyboard input taken")
	}
	if _, _, ok := parseRawMouse(raw(rimTypeMouse, 0, 1, 1)[:rawHeaderSize+10]); ok {
		t.Error("short input taken")
	}
}
