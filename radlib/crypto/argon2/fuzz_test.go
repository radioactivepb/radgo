package argon2

import (
	"strings"
	"testing"
)

// FuzzVerify feeds malformed encodings to the PHC parser. Limits are kept
// tiny so a parsed hash is quick to compute; a hash that decodes must
// re-encode to the same string (the parser is strict and canonical).
func FuzzVerify(f *testing.F) {
	f.Add(okHash, []byte("password"))
	f.Add("$argon2i$v=19$m=256,t=2,p=2$c29tZXNhbHQ$AAAAAAAAAAAAAAAAAAAAAA", []byte("password"))
	f.Add("$argon2d$v=16$m=64,t=1,p=1$c29tZXNhbHQ$AAAAAAAA", []byte(""))
	f.Add("$argon2id$m=64,t=1,p=1$c29tZXNhbHQ$AAAAAAAA", []byte(""))
	f.Add("$argon2id$v=19$m=64,t=1,p=1,keyid=AA$c29tZXNhbHQ$AAAAAA", []byte(""))
	f.Fuzz(func(t *testing.T, s string, pw []byte) {
		d, err := decode(s)
		if err == nil {
			if got := encode(d.mode, d.memory, d.time, d.threads, d.salt, d.key); got != s {
				t.Fatalf("decoded %q re-encodes as %q", s, got)
			}
		}
		ok, verr := VerifyWith(pw, s, &VerifyOptions{MaxMemory: 256, MaxTime: 2, MaxThreads: 4})
		if ok && verr != nil {
			t.Fatal("match with an error")
		}
		if err != nil && verr == nil {
			t.Fatalf("Verify accepted %q that decode rejects: %v", s, err)
		}
		_ = NeedsRehash(s, nil)
		_ = strings.Count(s, "$")
	})
}
