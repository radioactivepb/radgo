package jsonscan

import (
	"encoding/json"
	"testing"
)

func FuzzUnquote(f *testing.F) {
	for _, s := range []string{`"a\u0061"`, `"\ud800"`, `"\ud83d\ude00"`, `"\ud800\u0041"`, "\"\xff\"", `"\/\b"`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		var want string
		if json.Unmarshal(raw, &want) != nil {
			return
		}
		cfg := &Config{MaxSize: 1 << 20, MaxDepth: 10}
		got, ok := Unquote(raw)
		if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' && Scan(raw, cfg, nil) == nil && (!ok || got != want) {
			t.Fatalf("Unquote(%q) = %q, %v; encoding/json %q", raw, got, ok, want)
		}
	})
}

func TestTokensTile(t *testing.T) {
	src := []byte("\xef\xbb\xbf/*a*/{\"k\" : [1, true,false ,null,\"s\",],}//e")
	cfg := &Config{Dialect: Comments | TrailingCommas | BOM, MaxSize: 1 << 20, MaxDepth: 10}
	var kinds []Kind
	last := int64(0)
	err := Scan(src, cfg, func(tok Token) {
		if tok.Start < last || tok.End <= tok.Start {
			t.Fatalf("token %+v after %d", tok, last)
		}
		last = tok.End
		kinds = append(kinds, tok.Kind)
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Kind{ByteOrderMark, Comment, ObjectStart, Name, ArrayStart, Number, True, False, Null, String, TrailingComma, ArrayEnd, TrailingComma, ObjectEnd, Comment}
	if len(kinds) != len(want) {
		t.Fatalf("kinds %v", kinds)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("kinds %v, want %v", kinds, want)
		}
	}
}
