package zstd

import (
	"bytes"
	"os"
	"testing"
)

func TestDCZ(t *testing.T) {
	old, _ := os.ReadFile("../../README.md")
	cur := append(append([]byte(nil), old[:len(old)/2]...), []byte("a new paragraph in the middle\n")...)
	cur = append(cur, old[len(old)/2:]...)
	c, err := EncodeDCZ(cur, old, 3)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := Encode(cur, nil)
	if len(c) > 200 || len(c) >= len(plain) {
		t.Fatalf("dcz %d bytes, plain %d", len(c), len(plain))
	}
	got, err := DecodeDCZ(c, old)
	if err != nil || !bytes.Equal(got, cur) {
		t.Fatal(err)
	}
	if _, err := DecodeDCZ(c, cur); err == nil {
		t.Fatal("wrong dictionary accepted")
	}
	// the header is a skippable frame, so a plain decoder with the raw
	// dictionary reads it too
	if got, err := DecodeDict(c, RawDict(old)); err != nil || !bytes.Equal(got, cur) {
		t.Fatal("skippable header", err)
	}
	if dir := os.Getenv("ZSTD_DUMP"); dir != "" {
		os.WriteFile(dir+"/dcz.old", old, 0o644)
		os.WriteFile(dir+"/dcz.new", cur, 0o644)
		os.WriteFile(dir+"/dcz.dcz", c, 0o644)
	}
	if DCZWindowLog(100<<20) != 26 || DCZWindowLog(0) != 23 || DCZWindowLog(1<<30) != 27 {
		t.Fatal("window log")
	}
}
