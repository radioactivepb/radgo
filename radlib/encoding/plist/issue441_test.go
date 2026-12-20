package plist

import (
	"runtime"
	"strings"
	"testing"
)

// TestIssue441PathLinear checks that decoding into a typed value does not
// build a path string per element: a 64 KiB key over 50,000 array elements
// allocated 7 GiB.
func TestIssue441PathLinear(t *testing.T) {
	src := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>` + strings.Repeat("k", 64<<10) +
		`</key><array>` + strings.Repeat("<string/>", 50000) + `</array></dict></plist>`
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	var m map[string][]string
	_, err := Unmarshal([]byte(src), &m)
	runtime.ReadMemStats(&b)
	if err != nil {
		t.Fatal(err)
	}
	if mib := (b.TotalAlloc - a.TotalAlloc) >> 20; mib > 64 {
		t.Errorf("%d bytes of plist allocated %d MiB decoding into map[string][]string", len(src), mib)
	}
	if len(m[strings.Repeat("k", 64<<10)]) != 50000 {
		t.Errorf("decoded %d keys", len(m))
	}
}

// TestIssue441ErrorPath checks that errors still name the path.
func TestIssue441ErrorPath(t *testing.T) {
	src := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>a</key><array><dict><key>b</key><true/></dict></array></dict></plist>`
	var v struct {
		A []map[string]int `plist:"a"`
	}
	_, err := Unmarshal([]byte(src), &v)
	if err == nil || !strings.Contains(err.Error(), `(at "/a[0]/b")`) {
		t.Fatalf("err = %v, want path /a[0]/b", err)
	}
	var s string
	_, err = Unmarshal([]byte(src), &s)
	if err == nil || !strings.Contains(err.Error(), `(at "")`) {
		t.Fatalf("err = %v, want empty path", err)
	}
}
