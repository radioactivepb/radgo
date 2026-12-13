package intern

import (
	"fmt"
	"sync"
	"testing"
)

func TestTable(t *testing.T) {
	tb := NewTable("div", "span", "a")
	if tb.Lookup("span") != 2 || tb.String(3) != "a" || !tb.IsFixed(1) {
		t.Fatal("fixed atoms")
	}
	x := tb.Intern("custom-el")
	if x != 4 || tb.IsFixed(x) || tb.InternBytes([]byte("custom-el")) != x || tb.String(x) != "custom-el" {
		t.Fatal("dynamic atoms")
	}
	if tb.Lookup("nope") != 0 || tb.String(99) != "" || tb.Len() != 4 {
		t.Fatal("misses")
	}
	var zero Table
	if zero.Intern("a") != 1 || zero.String(1) != "a" {
		t.Fatal("zero table")
	}
}

func TestConcurrent(t *testing.T) {
	tb := NewTable()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 1000; i++ {
				s := fmt.Sprint(i % 100)
				if tb.String(tb.Intern(s)) != s {
					t.Error("mismatch")
					return
				}
			}
		}()
	}
	wg.Wait()
	if tb.Len() != 100 {
		t.Errorf("Len = %d", tb.Len())
	}
}

func BenchmarkLookupBytes(b *testing.B) {
	tb := NewTable("div", "span", "table", "tbody", "tr", "td")
	key := []byte("tbody")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		tb.LookupBytes(key)
	}
}
