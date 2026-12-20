package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/bits"
	"os"
	"time"

	"git.radon.win/radon/radlib-go/v2/compress/bsdiff"
	"git.radon.win/radon/radlib-go/v2/compress/zstd"
	"git.radon.win/radon/radlib-go/v2/crypto/minisign"
)

// The functions below are for release tooling: building and signing a
// manifest in CI.

// SignManifest encodes m as indented JSON and signs it, returning the
// manifest file and its .minisig signature file.
func SignManifest(m *Manifest, key *minisign.PrivateKey) (manifest, sig []byte, err error) {
	manifest, err = json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	manifest = append(manifest, '\n')
	comment := fmt.Sprintf("timestamp:%d\tversion:%s", time.Now().Unix(), m.Version)
	sig, err = minisign.Sign(key, manifest, comment)
	return manifest, sig, err
}

// HashFile returns the hex SHA-256 and size of a file, for Asset and
// Patch fields.
func HashFile(name string) (sum string, size int64, err error) {
	f, err := os.Open(name)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), size, err
}

// MakePatch makes a patch from old to new in the given format (Bsdiff or
// Zstd). Bsdiff patches are usually smaller; Zstd patches are much
// faster to make for large files. Zstd needs old and new together under
// 128 MiB.
func MakePatch(format string, old, new []byte) ([]byte, error) {
	switch format {
	case Bsdiff:
		return bsdiff.Diff(old, new)
	case Zstd:
		n := len(old) + len(new)
		wlog := max(bits.Len(uint(n)), 10)
		if wlog > 27 {
			return nil, fmt.Errorf("update: files too large for a zstd patch")
		}
		return zstd.Encode(new, &zstd.WriterOptions{Level: 19, Dict: zstd.RawDict(old), WindowLog: wlog})
	}
	return nil, fmt.Errorf("update: unknown patch format %q", format)
}
