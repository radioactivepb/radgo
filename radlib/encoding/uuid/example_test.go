package uuid_test

import (
	"encoding/json"
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radlib/encoding/uuid"
)

// Version 7 UUIDs sort in the order they were made, so they make good
// keys for notes, messages and database rows.
func ExampleNewV7() {
	first := uuid.NewV7()
	second := uuid.NewV7()
	ids := []uuid.UUID{second, first}
	slices.SortFunc(ids, uuid.UUID.Compare)
	fmt.Println(ids[0] == first, first.Version())
	// Output: true 7
}

// The same namespace and name always give the same version 5 UUID: the
// first line is the example of RFC 9562 Appendix A.4.
func ExampleNewV5() {
	fmt.Println(uuid.NewV5(uuid.NamespaceDNS(), []byte("www.example.com")))
	fmt.Println(uuid.NewV5(uuid.NamespaceURL(), []byte("https://example.com/notes/1")))
	// Output:
	// 2ed6657d-e927-568b-95e1-2665a8aea6a2
	// 45bf87c2-fc40-52fe-9190-8d7522f6b2a3
}

func ExampleParse() {
	for _, s := range []string{
		"017F22E2-79B0-7CC3-98C4-DC0C0C07398F", // RFC 9562 Appendix A.6
		"{919108f7-52d1-4320-9bac-f847db4148a8}",
		"not-a-uuid",
	} {
		u, err := uuid.Parse(s)
		if err != nil {
			fmt.Println(err)
			continue
		}
		t, ok := u.Time()
		fmt.Println(u, u.Version(), t.Format("2006-01-02 15:04:05.000"), ok)
	}
	// Output:
	// 017f22e2-79b0-7cc3-98c4-dc0c0c07398f 7 2022-02-22 19:22:22.000 true
	// 919108f7-52d1-4320-9bac-f847db4148a8 4 0001-01-01 00:00:00.000 false
	// uuid: invalid UUID: "not-a-uuid"
}

// A UUID is written as its canonical string by encoding/json, also as a
// map key.
func ExampleUUID_MarshalText() {
	type note struct {
		ID    uuid.UUID `json:"id"`
		Title string    `json:"title"`
	}
	b, _ := json.Marshal(note{ID: uuid.MustParse("01890a5d-ac96-774b-bcce-b302099a8057"), Title: "groceries"})
	fmt.Println(string(b))

	var n note
	err := json.Unmarshal([]byte(`{"id":"urn:uuid:01890A5D-AC96-774B-BCCE-B302099A8057"}`), &n)
	fmt.Println(n.ID, err)
	// Output:
	// {"id":"01890a5d-ac96-774b-bcce-b302099a8057","title":"groceries"}
	// 01890a5d-ac96-774b-bcce-b302099a8057 <nil>
}
