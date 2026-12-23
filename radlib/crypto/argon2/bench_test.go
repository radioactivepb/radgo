package argon2

import "testing"

func benchmark(b *testing.B, mode int, time, memory uint32, threads uint8) {
	password, salt := []byte("password"), []byte("choosing random salts is hard")
	b.SetBytes(int64(memory) * 1024 * int64(time))
	for b.Loop() {
		deriveKey(mode, password, salt, nil, nil, time, memory, uint32(threads), 32)
	}
}

func BenchmarkIDKeyT1M4MiBP1(b *testing.B)  { benchmark(b, argon2id, 1, 4*1024, 1) }
func BenchmarkIDKeyT3M64MiBP4(b *testing.B) { benchmark(b, argon2id, 3, 64*1024, 4) }
func BenchmarkKeyT3M64MiBP4(b *testing.B)   { benchmark(b, argon2i, 3, 64*1024, 4) }
