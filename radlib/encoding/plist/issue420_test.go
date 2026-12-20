package plist

import (
	"encoding/binary"
	"runtime"
	"testing"
)

// Issue #420: a binary plist array allocated room for every reference it
// claims (16 bytes each) before it decoded its first element. Objects may
// overlap, so 500 arrays nested through their first element can each claim
// nearly the whole file as their reference list. The dictionary branch
// caps its first allocation at 1024 entries; the array branch now does too.
func TestIssue420BinaryArrayPrealloc(t *testing.T) {
	const depth = 500
	const filler = 256 << 10
	data := []byte("bplist00")
	// Object k: AF 12 <count:4> <ref to k+1:2>; refs are 2 bytes.
	objEnd := 8 + 8*depth + filler
	tableLen := 4 * depth
	total := objEnd + tableLen // length without the trailer
	for k := 0; k < depth; k++ {
		p2 := 8 + 8*k + 6
		n := (total - p2) / 2
		var h [8]byte
		h[0], h[1] = 0xAF, 0x12
		binary.BigEndian.PutUint32(h[2:], uint32(n))
		binary.BigEndian.PutUint16(h[6:], uint16(k+1))
		data = append(data, h[:]...)
	}
	data = append(data, make([]byte, filler)...)
	for k := 0; k < depth; k++ {
		data = binary.BigEndian.AppendUint32(data, uint32(8+8*k))
	}
	var tr [32]byte
	tr[6], tr[7] = 4, 2
	binary.BigEndian.PutUint64(tr[8:], depth)
	binary.BigEndian.PutUint64(tr[16:], 0)
	binary.BigEndian.PutUint64(tr[24:], uint64(objEnd))
	data = append(data, tr[:]...)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var v any
	_, err := Unmarshal(data, &v)
	runtime.ReadMemStats(&after)
	alloc := after.TotalAlloc - before.TotalAlloc
	if err == nil {
		t.Error("the nested arrays decoded; the test input is wrong")
	}
	if alloc > 64*uint64(len(data)) {
		t.Fatalf("a %d-byte plist made Unmarshal allocate %d MiB", len(data), alloc>>20)
	}
}

// An array longer than the first allocation still decodes whole, and so
// does a dictionary (the sibling branch).
func TestIssue420LargeArrayRoundTrip(t *testing.T) {
	in := make([]any, 5000)
	dict := map[string]any{}
	for i := range in {
		in[i] = int64(i)
		dict[string(rune('a'+i%26))+string(rune('0'+i%10))+string(rune('A'+i/260))] = int64(i)
	}
	data, err := Marshal(map[string]any{"a": in, "d": dict}, Binary)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if _, err := Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	a, _ := out["a"].([]any)
	d, _ := out["d"].(map[string]any)
	if len(a) != len(in) || len(d) != len(dict) {
		t.Fatalf("got %d elements and %d keys, want %d and %d", len(a), len(d), len(in), len(dict))
	}
	for i, v := range a {
		if v != any(int64(i)) && v != any(uint64(i)) {
			t.Fatalf("a[%d] = %v (%T)", i, v, v)
		}
	}
}
