package dnsmsg

import (
	"encoding/hex"
	"testing"
)

func TestQuery(t *testing.T) {
	q, err := Query(0, "example.com", TypeA)
	if err != nil {
		t.Fatal(err)
	}
	// RFC 8484 section 4.1 example query (with ID 0)
	want := "000001000001000000000000076578616d706c6503636f6d0000010001"
	if hex.EncodeToString(q) != want {
		t.Fatalf("got %x", q)
	}
}

func TestParseCompressedCNAME(t *testing.T) {
	// www.example.com CNAME example.com, example.com A 93.184.216.34
	msg, _ := hex.DecodeString("1234818000010002000000000377777707" +
		"6578616d706c6503636f6d0000010001" +
		"c00c000500010000012c0002c010" +
		"c010000100010000012c00045db8d822")
	m, err := Parse(msg)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != 0x1234 || m.Question != "www.example.com" || len(m.Answers) != 2 {
		t.Fatalf("%+v", m)
	}
	ips := m.Addresses("www.example.com")
	if len(ips) != 1 || ips[0].String() != "93.184.216.34" {
		t.Fatalf("addresses %v", ips)
	}
}

func TestParseLoop(t *testing.T) {
	msg, _ := hex.DecodeString("123481800001000000000000c00c00010001")
	if _, err := Parse(msg); err == nil {
		t.Fatal("compression loop accepted")
	}
}

func TestParseNameTooLong(t *testing.T) {
	// header, then a question whose name is 5 labels of 63 octets (> 255)
	msg, _ := hex.DecodeString("123481800001000000000000")
	for i := 0; i < 5; i++ {
		msg = append(msg, 63)
		msg = append(msg, make([]byte, 63)...)
	}
	msg = append(msg, 0, 0, 1, 0, 1)
	if _, err := Parse(msg); err == nil {
		t.Fatal("over-long name accepted")
	}
}

func FuzzParse(f *testing.F) {
	msg, _ := hex.DecodeString("1234818000010002000000000377777707" +
		"6578616d706c6503636f6d0000010001" +
		"c00c000500010000012c0002c010" +
		"c010000100010000012c00045db8d822")
	f.Add(msg)
	f.Fuzz(func(t *testing.T, b []byte) {
		if m, err := Parse(b); err == nil {
			m.Addresses(m.Question)
		}
	})
}

func TestSVCBKeysOrdered(t *testing.T) {
	// HTTPS record whose keys go 3 then 1: invalid (RFC 9460 2.2).
	msg, _ := hex.DecodeString("1234818000010001000000000378797a0000410001" +
		"c00c0041000100000e10000f" + "0001" + "00" + "000300020050" + "0001000102")
	if _, err := Parse(msg); err == nil {
		t.Fatal("out-of-order SvcParamKeys accepted")
	}
}
