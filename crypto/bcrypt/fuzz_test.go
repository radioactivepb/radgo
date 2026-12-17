package bcrypt

import "testing"

// FuzzCompare feeds malformed hashes to the parser. Costs are capped low
// so each run is quick; a hash that parses must give a definite answer.
func FuzzCompare(f *testing.F) {
	f.Add([]byte(good), []byte("x"))
	f.Add([]byte("$2y$04$CCCCCCCCCCCCCCCCCCCCC.E5YPO9kmyuRGyh0XouQYb4YMJKvyOeW"), []byte("U*U"))
	f.Add([]byte("$2$05$/OK.fbVrR/bpIqNJ5ianF.CE5elHaaO4EbggVDjb8P19RukzXSM3ex"), []byte(""))
	f.Fuzz(func(t *testing.T, hash, pw []byte) {
		err := CompareHashAndPasswordWith(hash, pw, &CompareOptions{MaxCost: 5})
		c, cerr := Cost(hash)
		if cerr == nil && (c < MinCost || c > MaxCost) {
			t.Fatalf("Cost %d accepted", c)
		}
		if err == nil && cerr != nil {
			t.Fatalf("matched a hash Cost rejects: %v", cerr)
		}
	})
}
