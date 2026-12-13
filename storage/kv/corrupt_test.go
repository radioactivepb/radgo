package kv

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math/rand"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// buildImage makes a database image with several buckets, overflow values and
// freed pages.
func buildImage(t testing.TB, ps int) []byte {
	db := memOpen(t, nil, ps)
	r := rand.New(rand.NewSource(5))
	for round := 0; round < 6; round++ {
		must(t, db.Update(func(tx *Tx) error {
			for _, n := range []string{"a", "b"} {
				b, err := tx.CreateBucketIfNotExists(n)
				if err != nil {
					return err
				}
				for i := 0; i < 60; i++ {
					if err := b.Put([]byte(fmt.Sprintf("%s%03d", n, r.Intn(100))), []byte(randVal(r, ps))); err != nil {
						return err
					}
				}
				for i := 0; i < 20; i++ {
					b.Delete([]byte(fmt.Sprintf("%s%03d", n, r.Intn(100))))
				}
			}
			return nil
		}))
	}
	return append([]byte(nil), db.f.(*memFile).cur...)
}

// reseal recomputes every page checksum, so that damage reaches the
// structure checks instead of stopping at the checksum.
func reseal(img []byte, ps int) {
	for off := 2 * ps; off+ps <= len(img); off += ps {
		binary.LittleEndian.PutUint32(img[off:], crc32.Checksum(img[off+4:off+ps], castagnoli))
	}
}

// exercise opens an image and uses it every way it can; any panic is a bug.
func exercise(img []byte) {
	db, err := open(newMemFile(img), false, &Options{})
	if err != nil {
		return
	}
	db.Check()
	db.View(func(tx *Tx) error {
		names, err := tx.Buckets()
		if err != nil {
			return err
		}
		for _, n := range names {
			b, err := tx.Bucket(n)
			if err != nil {
				continue
			}
			c := b.Cursor()
			for _, _, ok, err := c.First(); ok && err == nil; _, _, ok, err = c.Next() {
			}
			for _, _, ok, err := c.Last(); ok && err == nil; _, _, ok, err = c.Prev() {
			}
			b.Get([]byte("a001"))
			c.Seek([]byte("b050"))
		}
		return nil
	})
	db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucketIfNotExists("a")
		if err != nil {
			return err
		}
		for i := 0; i < 50; i++ {
			if err := b.Put([]byte(fmt.Sprintf("a%03d", i*2)), make([]byte, 700*i%3000)); err != nil {
				return err
			}
			b.Delete([]byte(fmt.Sprintf("a%03d", i*3)))
		}
		tx.DeleteBucket("b")
		return nil
	})
}

func TestMutations(t *testing.T) {
	r := rand.New(rand.NewSource(9))
	rounds := 400
	if testing.Short() {
		rounds = 60
	}
	for _, ps := range []int{512, 1024} {
		orig := buildImage(t, ps)
		for i := 0; i < rounds; i++ {
			img := append([]byte(nil), orig...)
			for k := r.Intn(6) + 1; k > 0; k-- {
				p := r.Intn(len(img))
				switch r.Intn(3) {
				case 0:
					img[p] ^= byte(1 << r.Intn(8))
				case 1:
					img[p] = byte(r.Intn(256))
				default:
					q := min(len(img)-8, p)
					binary.LittleEndian.PutUint64(img[q:], r.Uint64()>>uint(r.Intn(60)))
				}
			}
			if r.Intn(2) == 0 {
				reseal(img, ps)
			}
			if r.Intn(10) == 0 {
				img = img[:r.Intn(len(img))]
			}
			done := make(chan struct{})
			go func() { defer close(done); exercise(img) }()
			select {
			case <-done:
			case <-time.After(testutil.Scale(10 * time.Second)):
				t.Fatalf("ps %d round %d: hung", ps, i)
			}
		}
	}
}

func FuzzOpen(f *testing.F) {
	img := buildImage(f, 512)
	f.Add(img)
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		a := append([]byte(nil), data...)
		exercise(a)
		reseal(data, 512)
		exercise(data)
	})
}
