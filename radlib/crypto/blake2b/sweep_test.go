package blake2b

import (
	"encoding/hex"
	"testing"
)

// BLAKE2b-384 vectors from Python's hashlib.blake2b(digest_size=48).
func TestBLAKE2b384(t *testing.T) {
	const plain = "6f56a82c8e7ef526dfe182eb5212f7db9df1317e57815dbda46083fc30f54ee6c66ba83be64b302d7cba6ce15bb556f4"
	const keyed = "bd7b5507ef53900065e9e1daec65e7181da8dfd2ed5a3a510bd6f42ec5725b3dd66a3fdcaf1981b41f08710487ebfcb6"
	s := Sum384([]byte("abc"))
	if got := hex.EncodeToString(s[:]); got != plain {
		t.Errorf("Sum384 = %s", got)
	}
	for key, want := range map[string]string{"": plain, "key": keyed} {
		h, err := New384([]byte(key))
		if err != nil {
			t.Fatal(err)
		}
		h.Write([]byte("abc"))
		if got := hex.EncodeToString(h.Sum(nil)); got != want || h.Size() != Size384 {
			t.Errorf("New384(%q) = %s (size %d)", key, got, h.Size())
		}
	}
	if _, err := New384(make([]byte, MaxKey+1)); err == nil {
		t.Error("New384 accepted a 65-byte key")
	}
}
