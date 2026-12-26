package homekit

import (
	"crypto/sha512"
	"crypto/subtle"
	"fmt"
	"io"
	"math/big"
)

// The client side of SRP-6a (RFC 5054) as HomeKit has it: the 3072 bit
// group of RFC 3526 with generator 5, SHA-512 and a fixed user name.

const (
	srpUser = "Pair-Setup"
	srpLen  = 384 // bytes of srpN
)

var (
	srpN, _ = new(big.Int).SetString(""+
		"FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74"+
		"020BBEA63B139B22514A08798E3404DDEF9519B3CD3A431B302B0A6DF25F1437"+
		"4FE1356D6D51C245E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7ED"+
		"EE386BFB5A899FA5AE9F24117C4B1FE649286651ECE45B3DC2007CB8A163BF05"+
		"98DA48361C55D39A69163FA8FD24CF5F83655D23DCA3AD961C62F356208552BB"+
		"9ED529077096966D670C354E4ABC9804F1746C08CA18217C32905E462E36CE3B"+
		"E39E772C180E86039B2783A2EC07A28FB5C55DF06F4C52C9DE2BCBF695581718"+
		"3995497CEA956AE515D2261898FA051015728E5A8AAAC42DAD33170D04507A33"+
		"A85521ABDF1CBA64ECFB850458DBEF0A8AEA71575D060C7DB3970F85A6E1E4C7"+
		"ABF5AE8CDB0933D71E8C94E04A25619DCEE3D2261AD2EE6BF12FFA06D98A0864"+
		"D87602733EC86A64521F2B18177B200CBBE117577A615D6C770988C0BAD946E2"+
		"08E24FA074E5AB3143DB5BFCE0FD108E4B82D120A93AD2CAFFFFFFFFFFFFFFFF", 16)
	srpG = big.NewInt(5)
)

type srpClient struct {
	public []byte // A
	key    []byte // K, the shared secret
	proof  []byte // M1
	expect []byte // M2, the accessory's proof
}

func hash512(parts ...[]byte) []byte {
	h := sha512.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func number(b []byte) *big.Int { return new(big.Int).SetBytes(b) }

func srpPad(v *big.Int) []byte { return v.FillBytes(make([]byte, srpLen)) }

// newSRP computes everything from the accessory's salt and public key.
//
// Implementations differ in whether they hash the numbers A and S with
// their leading zero bytes. So a new secret is drawn until neither has any,
// which one in 128 has.
func newSRP(user, pin string, salt, pubB []byte, random io.Reader) (*srpClient, error) {
	b := number(pubB)
	if len(pubB) > srpLen || b.Sign() == 0 || b.Cmp(srpN) >= 0 {
		return nil, fmt.Errorf("%w: the accessory's SRP key is out of range", ErrProtocol)
	}
	if len(salt) == 0 || len(salt) > 64 {
		return nil, fmt.Errorf("%w: SRP salt of %d bytes", ErrProtocol, len(salt))
	}
	k := number(hash512(srpN.Bytes(), srpPad(srpG)))
	x := number(hash512(salt, hash512([]byte(user+":"+pin))))
	// B - k*g^x
	base := new(big.Int).Exp(srpG, x, srpN)
	base.Sub(b, base.Mul(base, k)).Mod(base, srpN)

	var pubA, s *big.Int
	for tries := 0; ; tries++ {
		if tries == 64 { // base is a chosen number, such as 0
			return nil, fmt.Errorf("%w: unusable SRP key", ErrProtocol)
		}
		var r [32]byte
		if _, err := io.ReadFull(random, r[:]); err != nil {
			return nil, err
		}
		a := number(r[:])
		pubA = new(big.Int).Exp(srpG, a, srpN)
		if pubA.BitLen() <= 8*(srpLen-1) {
			continue
		}
		u := number(hash512(srpPad(pubA), srpPad(b)))
		e := u.Mul(u, x)
		s = new(big.Int).Exp(base, e.Add(e, a), srpN)
		if s.BitLen() > 8*(srpLen-1) {
			break
		}
	}

	c := &srpClient{public: pubA.Bytes(), key: hash512(s.Bytes())}
	group := hash512(srpN.Bytes())
	subtle.XORBytes(group, group, hash512(srpG.Bytes()))
	// B is hashed without its leading zero bytes. An accessory that hashes
	// them too fails about once in 256 times, as if the PIN was wrong, and
	// trying again helps.
	c.proof = hash512(group, hash512([]byte(user)), salt, c.public, b.Bytes(), c.key)
	c.expect = hash512(c.public, c.proof, c.key)
	return c, nil
}

func (c *srpClient) verify(proof []byte) bool {
	return subtle.ConstantTimeCompare(c.expect, proof) == 1
}
