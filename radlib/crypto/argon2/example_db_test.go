package argon2_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/crypto/argon2"
	"git.radon.win/radon/radgo/radlib/storage/kv"
)

// userStore keeps one Argon2id PHC string per user name in a storage/kv
// bucket. The PHC string holds the algorithm, its cost parameters, the
// random salt and the hash, so nothing else needs to be stored.
type userStore struct {
	db     *kv.DB
	params *argon2.Params
	// limits bound what a stored hash may ask for. A stored hash is
	// untrusted (a database can be edited), so allow no more than the
	// application itself writes, not the package defaults.
	limits *argon2.VerifyOptions
	// dummy is verified for unknown users, so that a login for a name that
	// does not exist costs as long as one that does.
	dummy string
}

var errBadLogin = errors.New("wrong user name or password")

func newUserStore(db *kv.DB, p *argon2.Params) (*userStore, error) {
	dummy, err := argon2.Hash([]byte("dummy password"), p)
	if err != nil {
		return nil, err
	}
	return &userStore{
		db:     db,
		params: p,
		limits: &argon2.VerifyOptions{MaxMemory: p.Memory, MaxTime: p.Time, MaxThreads: p.Threads,
			MaxWork: uint64(p.Memory) * uint64(p.Time)},
		dummy: dummy,
	}, nil
}

// SetPassword hashes password with a new random salt and stores it.
func (s *userStore) SetPassword(user string, password []byte) error {
	encoded, err := argon2.Hash(password, s.params)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *kv.Tx) error {
		b, err := tx.CreateBucketIfNotExists("passwords")
		if err != nil {
			return err
		}
		return b.Put([]byte(user), []byte(encoded))
	})
}

// Login reads the stored hash back and verifies password against it.
// argon2.VerifyWith compares the hashes in constant time.
func (s *userStore) Login(user string, password []byte) error {
	var encoded string
	err := s.db.View(func(tx *kv.Tx) error {
		b, err := tx.Bucket("passwords")
		if errors.Is(err, kv.ErrBucketNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		v, ok, err := b.Get([]byte(user))
		if ok {
			encoded = string(v)
		}
		return err
	})
	if err != nil {
		return err
	}
	known := encoded != ""
	if !known {
		encoded = s.dummy
	}
	ok, err := argon2.VerifyWith(password, encoded, s.limits)
	if err != nil {
		return err // corrupt or hostile stored hash: not a login failure
	}
	if !ok || !known {
		return errBadLogin
	}
	// A real application would now call argon2.NeedsRehash(encoded,
	// s.params) and, if it reports true, SetPassword(user, password) to
	// move the user to the current parameters.
	return nil
}

// Store passwords hashed and salted in a database, using only radlib: an
// Argon2id PHC string per user in a storage/kv file, read back and
// verified at login.
func Example_passwordDatabase() {
	dir, err := os.MkdirTemp("", "argon2-example")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)

	db, err := kv.Open(filepath.Join(dir, "users.db"), nil)
	if err != nil {
		panic(err)
	}
	defer db.Close()

	// Use nil (the RFC 9106 defaults: 64 MiB, 3 passes, 4 lanes) or
	// parameters tuned to your server; small ones keep this example fast.
	store, err := newUserStore(db, &argon2.Params{Memory: 1024, Time: 1, Threads: 1})
	if err != nil {
		panic(err)
	}
	if err := store.SetPassword("ada", []byte("correct horse battery staple")); err != nil {
		panic(err)
	}

	fmt.Println(store.Login("ada", []byte("correct horse battery staple")))
	fmt.Println(store.Login("ada", []byte("Tr0ub4dor&3")))
	fmt.Println(store.Login("bob", []byte("correct horse battery staple")))
	// Output:
	// <nil>
	// wrong user name or password
	// wrong user name or password
}
