package html

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// html5lib-tests tokenizer suite (testdata/tokenizer, from
// github.com/html5lib/html5lib-tests). Parse errors are not compared.
func TestTokenizerSuite(t *testing.T) {
	files, _ := filepath.Glob("testdata/tokenizer/*.test")
	if len(files) == 0 {
		t.Fatal("no test files")
	}
	total, skipped := 0, 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var suite struct {
			Tests []struct {
				Description   string
				Input         string
				Output        []json.RawMessage
				InitialStates []string
				LastStartTag  string
				DoubleEscaped bool
			}
		}
		if err := json.Unmarshal(b, &suite); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for _, tc := range suite.Tests {
			input := tc.Input
			if tc.DoubleEscaped {
				var ok bool
				if input, ok = unescapeJS(input); !ok {
					skipped++
					continue // lone surrogates cannot be represented in Go strings
				}
			}
			want, ok := expectTokens(tc.Output, tc.DoubleEscaped)
			if !ok {
				skipped++
				continue
			}
			states := tc.InitialStates
			if len(states) == 0 {
				states = []string{"Data state"}
			}
			for _, st := range states {
				total++
				z := NewTokenizerString(input)
				z.SetState(map[string]State{
					"Data state": DataState, "PLAINTEXT state": PLAINTEXTState, "RCDATA state": RCDATAState,
					"RAWTEXT state": RAWTEXTState, "Script data state": ScriptDataState, "CDATA section state": CDATASectionState,
				}[st])
				z.SetLastStartTag(tc.LastStartTag)
				got := tokensJSON(z)
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s: %s [%s]\ninput %q\n got %v\nwant %v", filepath.Base(f), tc.Description, st, input, got, want)
				}
			}
		}
	}
	t.Logf("%d cases, %d skipped (lone surrogates)", total, skipped)
}

func tokensJSON(z *Tokenizer) []string {
	var out []string
	text := ""
	flush := func() {
		if text != "" {
			out = append(out, fmt.Sprintf("Character %q", text))
			text = ""
		}
	}
	for {
		tok := z.Next()
		switch tok.Type {
		case EOFToken:
			flush()
			return out
		case TextToken:
			text += tok.Data
			continue
		}
		flush()
		switch tok.Type {
		case StartTagToken:
			attrs := map[string]string{}
			for _, a := range tok.Attr {
				attrs[a.Key] = a.Val
			}
			out = append(out, fmt.Sprintf("StartTag %q %s %v", tok.Data, canonAttrs(attrs), tok.SelfClosing))
		case EndTagToken:
			out = append(out, fmt.Sprintf("EndTag %q", tok.Data))
		case CommentToken:
			out = append(out, fmt.Sprintf("Comment %q", tok.Data))
		case ProcessingInstructionToken:
			out = append(out, fmt.Sprintf("PI %q %q", tok.Data, tok.Value))
		case DoctypeToken:
			out = append(out, fmt.Sprintf("DOCTYPE %s %s %s %v", optStr(tok.Data, tok.HasName), optStr(tok.PublicID, tok.HasPublicID), optStr(tok.SystemID, tok.HasSystemID), !tok.ForceQuirks))
		}
	}
}

func optStr(s string, ok bool) string {
	if !ok {
		return "null"
	}
	return strconv.Quote(s)
}

func canonAttrs(m map[string]string) string {
	b, _ := json.Marshal(m) // map keys are sorted
	return string(b)
}

func expectTokens(raw []json.RawMessage, dbl bool) ([]string, bool) {
	var out []string
	text := ""
	un := func(s string) (string, bool) {
		if dbl {
			return unescapeJS(s)
		}
		return s, true
	}
	for _, r := range raw {
		var tok []any
		json.Unmarshal(r, &tok)
		kind := tok[0].(string)
		if kind == "Character" {
			s, ok := un(tok[1].(string))
			if !ok {
				return nil, false
			}
			text += s
			continue
		}
		if text != "" {
			out = append(out, fmt.Sprintf("Character %q", text))
			text = ""
		}
		switch kind {
		case "StartTag":
			attrs := map[string]string{}
			for k, v := range tok[2].(map[string]any) {
				k, _ = un(k)
				attrs[k], _ = un(v.(string))
			}
			self := len(tok) > 3 && tok[3] == true
			name, _ := un(tok[1].(string))
			out = append(out, fmt.Sprintf("StartTag %q %s %v", name, canonAttrs(attrs), self))
		case "EndTag":
			name, _ := un(tok[1].(string))
			out = append(out, fmt.Sprintf("EndTag %q", name))
		case "Comment":
			s, ok := un(tok[1].(string))
			if !ok {
				return nil, false
			}
			out = append(out, fmt.Sprintf("Comment %q", s))
		case "ProcessingInstruction":
			out = append(out, fmt.Sprintf("PI %q %q", tok[1], tok[2]))
		case "DOCTYPE":
			opt := func(v any) string {
				if v == nil {
					return "null"
				}
				s, _ := un(v.(string))
				return strconv.Quote(s)
			}
			out = append(out, fmt.Sprintf("DOCTYPE %s %s %s %v", opt(tok[1]), opt(tok[2]), opt(tok[3]), tok[4]))
		}
	}
	if text != "" {
		out = append(out, fmt.Sprintf("Character %q", text))
	}
	return out, true
}

// unescapeJS decodes \uXXXX escapes; it fails on lone surrogates.
func unescapeJS(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+5 < len(s)+0 && i+6 <= len(s) && s[i+1] == 'u' {
			v, err := strconv.ParseUint(s[i+2:i+6], 16, 32)
			if err == nil {
				r := rune(v)
				if r >= 0xD800 && r <= 0xDBFF && i+12 <= len(s) && s[i+6] == '\\' && s[i+7] == 'u' {
					lo, err := strconv.ParseUint(s[i+8:i+12], 16, 32)
					if err == nil && lo >= 0xDC00 && lo <= 0xDFFF {
						b.WriteRune(0x10000 + (r-0xD800)<<10 + rune(lo-0xDC00))
						i += 11
						continue
					}
				}
				if r >= 0xD800 && r <= 0xDFFF {
					return "", false
				}
				b.WriteRune(r)
				i += 5
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String(), true
}
