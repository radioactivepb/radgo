package main

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignedRank(t *testing.T) {
	for _, c := range []struct {
		d    []float64
		want float64
	}{
		{[]float64{1, 2, 3, 4, 5, 6, 7, 8}, 2.0 / 256},
		{[]float64{-1, -2, -3, -4, -5, -6, -7, -8}, 2.0 / 256},
		{[]float64{1, -2, 3, -4, 5, -6, 7, -8}, 0.84375},
		{[]float64{1, 1, 1, 1, 1, 1}, 2.0 / 64}, // all tied
		{[]float64{0, 0, 0}, 1},
		{nil, 1},
	} {
		if got := signedRank(c.d); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("signedRank(%v) = %v, want %v", c.d, got, c.want)
		}
	}
}

func out(ns []float64, allocs, bytes int) string {
	var b strings.Builder
	b.WriteString("goos: linux\npkg: git.radon.win/radon/radgo/radui/widget\n")
	for _, v := range ns {
		fmt.Fprintf(&b, "BenchmarkRootPaint/1-14 \t 100\t %g ns/op\t 5.00 MB/s\t %d B/op\t %d allocs/op\n", v, bytes, allocs)
	}
	return b.String()
}

func TestRun(t *testing.T) {
	steady := []float64{100, 101, 99, 100, 102, 98, 100, 101}
	scale := func(f float64) []float64 {
		var v []float64
		for _, x := range steady {
			v = append(v, x*f)
		}
		return v
	}
	// A noisy machine: both trees swing together or apart.
	noisy := []float64{100, 240, 99, 180, 102, 98, 260, 101}
	for _, c := range []struct {
		name, base, head string
		args             []string
		code             int
		want             string
	}{
		{"same", out(steady, 3, 64), out(steady, 3, 64), nil, 0, "ok "},
		{"noise", out(steady, 3, 64), out(noisy, 3, 64), nil, 0, "ok "},
		{"slower", out(steady, 3, 64), out(scale(1.5), 3, 64), nil, 1, "time/op +50%"},
		{"a little slower", out(steady, 3, 64), out(scale(1.2), 3, 64), nil, 0, "warn"},
		{"one alloc more", out(steady, 3, 64), out(steady, 4, 64), nil, 1, "allocs/op 3 -> 4"},
		{"first alloc", out(steady, 0, 0), out(steady, 1, 16), nil, 1, "allocs/op 0 -> 1"},
		{"rounding", out(steady, 2700, 64), out(steady, 2701, 64), nil, 0, "ok "},
		{"more bytes", out(steady, 3, 1000), out(steady, 3, 2000), nil, 0, "B/op 1000 -> 2000"},
		{"allowed", out(steady, 3, 64), out(steady, 4, 64), []string{"-allow", "RootPaint"}, 0, "allowed"},
		{"too few runs", out(steady[:4], 3, 64), out(steady[:4], 3, 64), nil, 0, "too few to judge"},
		{"nothing shared", out(steady, 3, 64), "pkg: x\nBenchmarkOther-2 1 5 ns/op\n", nil, 2, "no benchmark is in both"},
		{"nothing ran", "", "PASS\n", nil, 2, "no benchmark is in both"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			b, h := filepath.Join(dir, "base"), filepath.Join(dir, "head")
			for p, s := range map[string]string{b: c.base, h: c.head} {
				if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var w bytes.Buffer
			if code := run(append(c.args, b, h), &w); code != c.code || !strings.Contains(w.String(), c.want) {
				t.Fatalf("code %d, want %d with %q:\n%s", code, c.code, c.want, w.String())
			}
		})
	}
}

func TestParseKeys(t *testing.T) {
	_, order, err := parse(strings.NewReader("pkg: git.radon.win/radon/radgo/radlib/text/vt\nBenchmarkWriteASCII-8 1 5 ns/op\nBenchmarkFind/(?i)x-8 1 5 ns/op\n"))
	if err != nil || fmt.Sprint(order) != "[radlib/text/vt WriteASCII radlib/text/vt Find/(?i)x]" {
		t.Fatal(order, err)
	}
}
