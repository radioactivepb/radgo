package build

import (
	"bufio"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"git.radon.win/radon/radgo/radlib/crypto/md4"
)

// writeZsync writes the control file zsync and AppImageUpdate read to
// fetch only the parts of file that changed: a header, then for every
// block a short rolling checksum and a short MD4. It follows zsync
// 0.6.2's zsyncmake. The file is named by its base name, which a
// downloader resolves against the address of the control file.
func writeZsync(out, file string, mtime time.Time) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	length := fi.Size()
	blocksize := int64(2048)
	if length >= 100_000_000 {
		blocksize = 4096
	}
	// How many bytes of each checksum keep false matches unlikely, from
	// zsyncmake.
	seq := 1
	if length > blocksize {
		seq = 2
	}
	l, bs := float64(length), float64(blocksize)
	rsumLen := int(math.Ceil(((math.Log(l)+math.Log(bs))/math.Ln2 - 8.6) / float64(seq) / 8))
	rsumLen = min(max(rsumLen, 2), 4)
	blocks := 1 + l/bs
	sumLen := int(math.Ceil((20 + (math.Log(l)+math.Log(blocks))/math.Ln2) / float64(seq) / 8))
	sumLen = max(sumLen, int((7.9+(20+math.Log(blocks)/math.Ln2))/8))
	sumLen = min(sumLen, md4.Size)

	whole := sha1.New()
	var sums []byte
	block := make([]byte, blocksize)
	for {
		n, err := io.ReadFull(f, block)
		if n > 0 {
			whole.Write(block[:n])
			clear(block[n:]) // the last block is padded with zeros
			var a, b uint16
			for i, c := range block {
				a += uint16(c)
				b += uint16(len(block)-i) * uint16(c)
			}
			var r [4]byte
			binary.BigEndian.PutUint16(r[:2], a)
			binary.BigEndian.PutUint16(r[2:], b)
			sums = append(sums, r[4-rsumLen:]...)
			h := md4.Sum(block)
			sums = append(sums, h[:sumLen]...)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return err
		}
	}

	name := filepath.Base(file)
	o, err := os.CreateTemp(filepath.Dir(out), filepath.Base(out)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(o.Name()) // no-op after the rename
	defer o.Close()
	w := bufio.NewWriter(o)
	fmt.Fprintf(w, "zsync: 0.6.2\nFilename: %s\n", name)
	if !mtime.IsZero() {
		fmt.Fprintf(w, "MTime: %s\n", mtime.UTC().Format("Mon, 02 Jan 2006 15:04:05 -0700"))
	}
	fmt.Fprintf(w, "Blocksize: %d\nLength: %d\nHash-Lengths: %d,%d,%d\nURL: %s\nSHA-1: %s\n\n",
		blocksize, length, seq, rsumLen, sumLen, url.PathEscape(name), hex.EncodeToString(whole.Sum(nil)))
	w.Write(sums)
	if err := w.Flush(); err != nil {
		return err
	}
	if err := o.Close(); err != nil {
		return err
	}
	if err := os.Chmod(o.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(o.Name(), out)
}
