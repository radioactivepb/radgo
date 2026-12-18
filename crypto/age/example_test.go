package age_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"

	"git.radon.win/radon/radlib-go/v2/crypto/age"
)

// Encrypt to a public key and decrypt with the matching secret key.
func Example() {
	identity, err := age.GenerateX25519Identity() // keep identity.String() secret
	if err != nil {
		log.Fatal(err)
	}
	recipient := identity.Recipient() // share recipient.String(), "age1..."

	var file bytes.Buffer
	w, err := age.Encrypt(&file, recipient)
	if err != nil {
		log.Fatal(err)
	}
	io.WriteString(w, "meet at noon")
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}

	r, err := age.Decrypt(&file, identity)
	if err != nil {
		log.Fatal(err)
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(plain))
	// Output: meet at noon
}

// Encrypt with a passphrase, in the armored text form.
func ExampleNewScryptRecipient() {
	recipient, err := age.NewScryptRecipient("correct horse battery staple")
	if err != nil {
		log.Fatal(err)
	}
	recipient.SetWorkFactor(10) // fast for the example; leave the default in apps

	var file bytes.Buffer
	armor := age.NewArmorWriter(&file)
	w, err := age.Encrypt(armor, recipient)
	if err != nil {
		log.Fatal(err)
	}
	io.WriteString(w, "diary entry")
	w.Close()
	armor.Close()
	fmt.Println(strings.SplitN(file.String(), "\n", 2)[0])

	identity, _ := age.NewScryptIdentity("wrong passphrase")
	_, err = age.Decrypt(bytes.NewReader(file.Bytes()), identity)
	fmt.Println(errors.Is(err, age.ErrNoIdentityMatch))

	identity, _ = age.NewScryptIdentity("correct horse battery staple")
	r, err := age.Decrypt(bytes.NewReader(file.Bytes()), identity)
	if err != nil {
		log.Fatal(err)
	}
	plain, _ := io.ReadAll(r)
	fmt.Println(string(plain))
	// Output:
	// -----BEGIN AGE ENCRYPTED FILE-----
	// true
	// diary entry
}

// Read the keys of an identity file written by age-keygen.
func ExampleParseIdentities() {
	keyFile := `# created: 2026-12-18T10:00:00Z
# public key: age1xmwwc06ly3ee5rytxm9mflaz2u56jjj36s0mypdrwsvlul66mv4q47ryef
AGE-SECRET-KEY-1EGTZVFFV20835NWYV6270LXYVK2VKNX2MMDKWYKLMGR48UAWX40Q2P2LM0
`
	ids, err := age.ParseIdentities(strings.NewReader(keyFile))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(ids), ids[0].(*age.X25519Identity).Recipient())
	// Output: 1 age1xmwwc06ly3ee5rytxm9mflaz2u56jjj36s0mypdrwsvlul66mv4q47ryef
}
