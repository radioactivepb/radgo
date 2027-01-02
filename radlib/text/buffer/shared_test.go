package buffer

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

// A long string is used where it is, by every Buffer that gets it, and edits
// leave it alone. A short one is copied.
func TestSharedString(t *testing.T) {
	line := "one line of the text\n"
	long := strings.Repeat(line, 8<<20/len(line))
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	var bufs []*Buffer
	for range 4 {
		b := New(nil)
		b.ReplaceString(0, 0, long)
		bufs = append(bufs, b)
	}
	runtime.ReadMemStats(&m1)
	if got := m1.TotalAlloc - m0.TotalAlloc; got > uint64(len(long)/2) {
		t.Errorf("four buffers of a text of %d bytes allocate %d", len(long), got)
	}
	b := bufs[0]
	b.InsertString(5, "XYZ")
	b.Delete(100, 50)
	b.ReplaceString(b.Len()-4, 2, "QQ")
	want := long[:5] + "XYZ" + long[5:97] + long[147:]
	want = want[:len(want)-4] + "QQ" + want[len(want)-2:]
	if b.String() != want {
		t.Error("the text is wrong after edits")
	}
	if long != strings.Repeat(line, len(long)/len(line)) || bufs[1].String() != long {
		t.Error("an edit changed the string")
	}
	for b.Undo() != nil {
	}

	small := long[:100]
	c := New(nil)
	c.InsertString(0, small)
	if p := c.Line(0); len(p) > 0 && unsafe.SliceData(p) == unsafe.StringData(small) {
		t.Error("a short string is not copied")
	}
}
