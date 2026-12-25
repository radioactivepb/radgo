package table_test

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/storage/kv"
	"git.radon.win/radon/radgo/radlib/storage/kv/table"
)

type tableUser struct {
	ID    string
	Email string
	Group string
	Tags  []string
	At    time.Time
}

func tableUserSchema() table.Schema[tableUser] {
	return table.Schema[tableUser]{
		Name: "users",
		Key:  func(u tableUser) []byte { return []byte(u.ID) },
		Indexes: []table.Index[tableUser]{
			{Name: "email", Unique: true, Key: func(u tableUser) []byte {
				if u.Email == "" {
					return nil
				}
				return []byte(u.Email)
			}},
			{Name: "group", Key: func(u tableUser) []byte { return table.Tuple([]byte(u.Group), table.Time(u.At)) }},
			{Name: "tag", Keys: func(u tableUser) [][]byte {
				var out [][]byte
				for _, t := range u.Tags {
					out = append(out, []byte(t))
				}
				return out
			}},
		},
	}
}

func tableOpenDB(t testing.TB, path string, o *kv.Options) *kv.DB {
	t.Helper()
	if path == "" {
		path = filepath.Join(t.TempDir(), "t.db")
	}
	db, err := kv.Open(path, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func tableNew[T any](t testing.TB, db *kv.DB, s table.Schema[T]) *table.Collection[T] {
	t.Helper()
	c, err := table.New(db, s)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func tableMustCheck[T any](t testing.TB, db *kv.DB, c *table.Collection[T]) {
	t.Helper()
	if err := db.View(func(tx *kv.Tx) error { return c.Check(tx) }); err != nil {
		t.Fatal(err)
	}
	if err := db.Check(); err != nil {
		t.Fatal(err)
	}
}

func tableIDs(t testing.TB, db *kv.DB, c *table.Collection[tableUser], q table.Query) []string {
	t.Helper()
	var ids []string
	err := db.View(func(tx *kv.Tx) error {
		for u, err := range c.Find(tx, q) {
			if err != nil {
				return err
			}
			ids = append(ids, u.ID)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

var tableT0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func TestTableBasic(t *testing.T) {
	db := tableOpenDB(t, "", nil)
	c := tableNew(t, db, tableUserSchema())
	users := []tableUser{
		{ID: "u1", Email: "a@x", Group: "ops", Tags: []string{"red", "blue"}, At: tableT0.Add(3 * time.Hour)},
		{ID: "u2", Email: "b@x", Group: "ops", Tags: []string{"blue"}, At: tableT0.Add(1 * time.Hour)},
		{ID: "u3", Email: "c@x", Group: "op", Tags: []string{"blue", "blue"}, At: tableT0},
		{ID: "u4", Group: "dev", At: tableT0.Add(2 * time.Hour)},
	}
	err := db.Update(func(tx *kv.Tx) error {
		for _, u := range users {
			if err := c.Put(tx, u); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tableMustCheck(t, db, c)

	for _, tc := range []struct {
		q    table.Query
		want string
	}{
		{table.Query{}, "u1 u2 u3 u4"},
		{table.Query{Reverse: true, Limit: 2}, "u4 u3"},
		{table.Query{Start: []byte("u2"), End: []byte("u4")}, "u2 u3"},
		{table.Query{Prefix: []byte("u"), Start: []byte("u3"), Reverse: true}, "u4 u3"},
		{table.Query{Index: "group", Prefix: table.Tuple([]byte("ops"))}, "u2 u1"},
		{table.Query{Index: "group", Prefix: table.Tuple([]byte("ops")), Reverse: true}, "u1 u2"},
		{table.Query{Index: "group", Prefix: []byte("op")}, "u3 u2 u1"},
		{table.Query{Index: "group", Start: table.Tuple([]byte("ops"), table.Time(tableT0.Add(2*time.Hour)))}, "u1"},
		{table.Query{Index: "group", End: table.Tuple([]byte("ops"))}, "u4 u3"},
		{table.Query{Index: "tag", Prefix: table.Tuple([]byte("blue"))[:4]}, "u1 u2 u3"},
		{table.Query{Index: "tag", Start: []byte("blue"), End: []byte("blue\x00")}, "u1 u2 u3"},
		{table.Query{Index: "tag", Start: []byte("c")}, "u1"},
		{table.Query{Index: "email"}, "u1 u2 u3"},
		{table.Query{Index: "tag", Value: []byte("red")}, "u1"},
		{table.Query{Index: "tag", Value: []byte("blue"), Reverse: true, Limit: 2}, "u3 u2"},
		{table.Query{Index: "tag", Value: []byte("blu")}, ""},
		{table.Query{Value: []byte("u2")}, "u2"},
		{table.Query{Value: []byte("u2"), Start: []byte("u3")}, ""},
		{table.Query{Index: "email", Reverse: true, Start: []byte("b@x")}, "u3 u2"},
	} {
		if got := strings.Join(tableIDs(t, db, c, tc.q), " "); got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.q, got, tc.want)
		}
	}

	err = db.View(func(tx *kv.Tx) error {
		u, ok, err := c.GetBy(tx, "email", []byte("b@x"))
		if err != nil || !ok || u.ID != "u2" {
			t.Errorf("GetBy email = %v %v %v", u.ID, ok, err)
		}
		u, ok, err = c.GetBy(tx, "tag", []byte("blue"))
		if err != nil || !ok || u.ID != "u1" {
			t.Errorf("GetBy tag = %v %v %v", u.ID, ok, err)
		}
		if _, ok, err = c.GetBy(tx, "email", []byte("b@")); ok || err != nil {
			t.Errorf("GetBy prefix matched: %v %v", ok, err)
		}
		if _, _, err = c.GetBy(tx, "nope", nil); !errors.Is(err, table.ErrUnknownIndex) {
			t.Errorf("GetBy unknown index: %v", err)
		}
		for _, err := range c.Find(tx, table.Query{Index: "nope"}) {
			if !errors.Is(err, table.ErrUnknownIndex) {
				t.Errorf("Find unknown index: %v", err)
			}
		}
		u, ok, err = c.Get(tx, []byte("u3"))
		if err != nil || !ok || u.Email != "c@x" || !u.At.Equal(tableT0) {
			t.Errorf("Get = %+v %v %v", u, ok, err)
		}
		if _, ok, _ = c.Get(tx, []byte("zz")); ok {
			t.Error("Get of a missing key found something")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Update moves the record between index values; delete removes it.
	err = db.Update(func(tx *kv.Tx) error {
		u := users[0]
		u.Group, u.Tags, u.Email = "dev", []string{"green"}, "z@x"
		if err := c.Put(tx, u); err != nil {
			return err
		}
		return c.Delete(tx, []byte("u2"))
	})
	if err != nil {
		t.Fatal(err)
	}
	tableMustCheck(t, db, c)
	if got := strings.Join(tableIDs(t, db, c, table.Query{Index: "tag"}), " "); got != "u3 u1" {
		t.Errorf("tags after update: %q", got)
	}
	if got := strings.Join(tableIDs(t, db, c, table.Query{Index: "email"}), " "); got != "u3 u1" {
		t.Errorf("emails after update: %q", got)
	}
	if got := strings.Join(tableIDs(t, db, c, table.Query{Index: "group", Prefix: table.Tuple([]byte("dev"))}), " "); got != "u4 u1" {
		t.Errorf("dev group after update: %q", got)
	}
}

func TestTableUniqueLeavesTxUnchanged(t *testing.T) {
	db := tableOpenDB(t, "", nil)
	// The unique index goes last, so the non-unique "group" and "tag"
	// changes come first and must be held back when it fails.
	s := tableUserSchema()
	s.Indexes = append(s.Indexes[1:], s.Indexes[0])
	c := tableNew(t, db, s)
	err := db.Update(func(tx *kv.Tx) error {
		if err := c.Put(tx, tableUser{ID: "a", Email: "same", Group: "g", Tags: []string{"t"}}); err != nil {
			return err
		}
		err := c.Put(tx, tableUser{ID: "b", Email: "same", Group: "h", Tags: []string{"u"}})
		var de *table.DuplicateError
		if !errors.As(err, &de) || !errors.Is(err, table.ErrDuplicate) || de.Index != "email" || string(de.Key) != "a" || string(de.Value) != "same" {
			t.Errorf("duplicate Put: %v", err)
		}
		// A changed record that takes another's unique value also fails
		// without touching anything.
		if err := c.Put(tx, tableUser{ID: "c", Email: "other", Group: "g"}); err != nil {
			return err
		}
		if err := c.Put(tx, tableUser{ID: "c", Email: "same", Group: "zz", Tags: []string{"v"}}); !errors.Is(err, table.ErrDuplicate) {
			t.Errorf("duplicate update: %v", err)
		}
		return c.Check(tx) // the same transaction goes on and commits
	})
	if err != nil {
		t.Fatal(err)
	}
	tableMustCheck(t, db, c)
	if got := strings.Join(tableIDs(t, db, c, table.Query{}), " "); got != "a c" {
		t.Errorf("records: %q", got)
	}
	if got := strings.Join(tableIDs(t, db, c, table.Query{Index: "group", Prefix: table.Tuple([]byte("g"))}), " "); got != "a c" {
		t.Errorf("group g: %q", got)
	}
}

func TestTableRollback(t *testing.T) {
	db := tableOpenDB(t, "", nil)
	c := tableNew(t, db, tableUserSchema())
	put := func(tx *kv.Tx, id, email, group string, tags ...string) {
		if err := c.Put(tx, tableUser{ID: id, Email: email, Group: group, Tags: tags}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Update(func(tx *kv.Tx) error {
		put(tx, "a", "a@", "g1", "x")
		put(tx, "b", "b@", "g1", "y")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before := tableDump(t, db)
	boom := errors.New("boom")
	err := db.Update(func(tx *kv.Tx) error {
		put(tx, "a", "a2@", "g2", "z")
		put(tx, "c", "c@", "g1", "x", "y")
		if err := c.Delete(tx, []byte("b")); err != nil {
			return err
		}
		return boom
	})
	if err != boom {
		t.Fatal(err)
	}
	func() {
		defer func() { recover() }()
		db.Update(func(tx *kv.Tx) error {
			put(tx, "d", "d@", "g3")
			if err := c.Delete(tx, []byte("a")); err != nil {
				return err
			}
			panic("crash in fn")
		})
	}()
	tx, err := db.Begin(true)
	if err != nil {
		t.Fatal(err)
	}
	put(tx, "e", "e@", "g1")
	tx.Rollback()
	if after := tableDump(t, db); after != before {
		t.Errorf("rollback changed the bucket:\n%s\nvs\n%s", before, after)
	}
	tableMustCheck(t, db, c)
}

// tableDump returns every key and value of the users bucket.
func tableDump(t testing.TB, db *kv.DB, name ...string) string {
	t.Helper()
	var sb strings.Builder
	err := db.View(func(tx *kv.Tx) error {
		bn := "users"
		if len(name) > 0 {
			bn = name[0]
		}
		b, err := tx.Bucket(bn)
		if err != nil {
			return err
		}
		for kv, err := range b.Scan(nil, nil) {
			if err != nil {
				return err
			}
			fmt.Fprintf(&sb, "%q=%q\n", kv[0], kv[1])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

// TestTableModel runs random puts, deletes, rollbacks and queries against
// a plain map.
func TestTableModel(t *testing.T) {
	db := tableOpenDB(t, "", &kv.Options{NoSync: true, PageSize: 512})
	c := tableNew(t, db, tableUserSchema())
	rng := rand.New(rand.NewSource(1))
	model := map[string]tableUser{}
	rounds := 300
	if testing.Short() {
		rounds = 80
	}
	randUser := func() tableUser {
		u := tableUser{
			ID:    fmt.Sprintf("k%02d", rng.Intn(40)),
			Group: []string{"a", "ab", "b", "a\x00", ""}[rng.Intn(5)],
			At:    tableT0.Add(time.Duration(rng.Intn(5)) * time.Hour),
		}
		if rng.Intn(3) > 0 {
			u.Email = fmt.Sprintf("e%d", rng.Intn(30))
		}
		for range rng.Intn(4) {
			u.Tags = append(u.Tags, []string{"x", "y", "z", "x\x00y"}[rng.Intn(4)])
		}
		return u
	}
	for round := range rounds {
		next := tableClone(model)
		rollback := rng.Intn(4) == 0
		err := db.Update(func(tx *kv.Tx) error {
			for range 1 + rng.Intn(8) {
				if rng.Intn(4) == 0 {
					u := randUser()
					if err := c.Delete(tx, []byte(u.ID)); err != nil {
						return err
					}
					delete(next, u.ID)
					continue
				}
				u := randUser()
				err := c.Put(tx, u)
				dup := false
				for id, o := range next {
					if id != u.ID && u.Email != "" && o.Email == u.Email {
						dup = true
					}
				}
				if dup != errors.Is(err, table.ErrDuplicate) || (!dup && err != nil) {
					return fmt.Errorf("Put %+v: dup %v, err %v", u, dup, err)
				}
				if err == nil {
					next[u.ID] = u
				}
			}
			if rollback {
				return errors.New("rollback")
			}
			return nil
		})
		if rollback {
			if err == nil || err.Error() != "rollback" {
				t.Fatal(err)
			}
		} else if err != nil {
			t.Fatal(err)
		} else {
			model = next
		}
		tableMustCheck(t, db, c)
		tableCompare(t, round, db, c, model, rng)
	}
}

func tableClone(m map[string]tableUser) map[string]tableUser {
	out := make(map[string]tableUser, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func tableCompare(t *testing.T, round int, db *kv.DB, c *table.Collection[tableUser], model map[string]tableUser, rng *rand.Rand) {
	t.Helper()
	type ent struct{ val, id string }
	var byGroup, byTag []ent
	for id, u := range model {
		byGroup = append(byGroup, ent{string(table.Tuple([]byte(u.Group), table.Time(u.At))), id})
		seen := map[string]bool{}
		for _, tg := range u.Tags {
			if !seen[tg] {
				seen[tg] = true
				byTag = append(byTag, ent{tg, id})
			}
		}
	}
	for _, es := range [][]ent{byGroup, byTag} {
		sort.Slice(es, func(i, j int) bool {
			if es[i].val != es[j].val {
				return es[i].val < es[j].val
			}
			return es[i].id < es[j].id
		})
	}
	for name, es := range map[string][]ent{"group": byGroup, "tag": byTag} {
		start := []byte{byte(rng.Intn(3) + 'w')}
		if name == "group" {
			start = table.Tuple([]byte("ab"))
		}
		var want, wantRange, wantPrefix []string
		for _, e := range es {
			want = append(want, e.id)
			if e.val >= string(start) {
				wantRange = append(wantRange, e.id)
			}
			if strings.HasPrefix(e.val, "x") || strings.HasPrefix(e.val, string(table.Tuple([]byte("a")))) {
				wantPrefix = append(wantPrefix, e.id)
			}
		}
		prefix := []byte("x")
		if name == "group" {
			prefix = table.Tuple([]byte("a"))
		}
		if got := tableIDs(t, db, c, table.Query{Index: name}); !slices.Equal(got, want) {
			t.Fatalf("round %d %s: got %v want %v", round, name, got, want)
		}
		if got := tableIDs(t, db, c, table.Query{Index: name, Start: start}); !slices.Equal(got, wantRange) {
			t.Fatalf("round %d %s from %q: got %v want %v", round, name, start, got, wantRange)
		}
		if got := tableIDs(t, db, c, table.Query{Index: name, Prefix: prefix}); !slices.Equal(got, wantPrefix) {
			t.Fatalf("round %d %s prefix %q: got %v want %v", round, name, prefix, got, wantPrefix)
		}
		slices.Reverse(want)
		// Paged and reversed, three at a time.
		var got []string
		q := table.Query{Index: name, Reverse: true, Limit: 3}
		for {
			var page []tableUser
			var next []byte
			if err := db.View(func(tx *kv.Tx) (err error) {
				page, next, err = c.Page(tx, q)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			for _, u := range page {
				got = append(got, u.ID)
			}
			if next == nil {
				break
			}
			if len(page) != 3 {
				t.Fatalf("short page %d with a next", len(page))
			}
			q.After = next
		}
		if !slices.Equal(got, want) {
			t.Fatalf("round %d %s paged reverse: got %v want %v", round, name, got, want)
		}
	}
}

func TestTablePageStable(t *testing.T) {
	db := tableOpenDB(t, "", nil)
	c := tableNew(t, db, tableUserSchema())
	db.Update(func(tx *kv.Tx) error {
		for i := range 10 {
			if err := c.Put(tx, tableUser{ID: fmt.Sprintf("u%d", i), Group: "g", At: tableT0.Add(time.Duration(i) * time.Minute)}); err != nil {
				return err
			}
		}
		return nil
	})
	q := table.Query{Index: "group", Prefix: table.Tuple([]byte("g")), Limit: 4}
	var page []tableUser
	var next []byte
	db.View(func(tx *kv.Tx) (err error) { page, next, err = c.Page(tx, q); return })
	if len(page) != 4 || page[3].ID != "u3" || next == nil {
		t.Fatalf("first page: %v %q", page, next)
	}
	// Changes before the cursor do not shift the next page.
	db.Update(func(tx *kv.Tx) error {
		c.Delete(tx, []byte("u0"))
		c.Delete(tx, []byte("u3"))
		return c.Put(tx, tableUser{ID: "new", Group: "g", At: tableT0.Add(-time.Hour)})
	})
	q.After = next
	db.View(func(tx *kv.Tx) (err error) { page, next, err = c.Page(tx, q); return })
	if len(page) != 4 || page[0].ID != "u4" || page[3].ID != "u7" || next == nil {
		t.Fatalf("second page: %v %q", page, next)
	}
	q.After = next
	db.View(func(tx *kv.Tx) (err error) { page, next, err = c.Page(tx, q); return })
	if len(page) != 2 || page[1].ID != "u9" || next != nil {
		t.Fatalf("last page: %v %q", page, next)
	}
}

// TestTableCodecRoundTrip: CBOR keeps times to within a fraction of a
// microsecond; entries must follow the stored value, or replacing the
// record would leave the old entry behind.
func TestTableCodecRoundTrip(t *testing.T) {
	db := tableOpenDB(t, "", nil)
	c := tableNew(t, db, tableUserSchema())
	at := time.Date(2026, 5, 6, 7, 8, 9, 123456789, time.UTC)
	for _, g := range []string{"one", "two"} {
		if err := db.Update(func(tx *kv.Tx) error {
			return c.Put(tx, tableUser{ID: "x", Group: g, At: at})
		}); err != nil {
			t.Fatal(err)
		}
		tableMustCheck(t, db, c)
	}
	if got := tableIDs(t, db, c, table.Query{Index: "group"}); len(got) != 1 {
		t.Fatalf("group index holds %v", got)
	}
	if err := db.Update(func(tx *kv.Tx) error { return c.Delete(tx, []byte("x")) }); err != nil {
		t.Fatal(err)
	}
	tableMustCheck(t, db, c)
	if got := tableDump(t, db); strings.Contains(got, `"i`) || strings.Contains(got, `"r`) {
		t.Fatalf("entries left after delete:\n%s", got)
	}
}

func TestTableErrors(t *testing.T) {
	db := tableOpenDB(t, "", &kv.Options{PageSize: 512})
	c := tableNew(t, db, tableUserSchema())
	err := db.Update(func(tx *kv.Tx) error {
		if err := c.Put(tx, tableUser{}); !errors.Is(err, table.ErrNoKey) {
			t.Errorf("empty key: %v", err)
		}
		if err := c.Put(tx, tableUser{ID: strings.Repeat("k", 64)}); !errors.Is(err, kv.ErrKeyTooLarge) {
			t.Errorf("long key: %v", err)
		}
		if err := c.Put(tx, tableUser{ID: "k", Email: strings.Repeat("e", 70)}); !errors.Is(err, kv.ErrKeyTooLarge) {
			t.Errorf("long index value: %v", err)
		}
		return c.Check(tx)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := tableDump(t, db); strings.Contains(got, `"r`) || strings.Contains(got, `"i`) {
		t.Errorf("failed puts left data:\n%s", got)
	}
	err = db.View(func(tx *kv.Tx) error { return c.Put(tx, tableUser{ID: "k"}) })
	if !errors.Is(err, kv.ErrReadOnly) {
		t.Errorf("Put in a read tx: %v", err)
	}
	err = db.View(func(tx *kv.Tx) error { return c.Delete(tx, []byte("k")) })
	if !errors.Is(err, kv.ErrReadOnly) {
		t.Errorf("Delete in a read tx: %v", err)
	}

	for _, s := range []table.Schema[tableUser]{
		{Key: tableUserSchema().Key},
		{Name: "x"},
		{Name: "x", Key: tableUserSchema().Key, Indexes: []table.Index[tableUser]{{Name: "a"}}},
		{Name: "x", Key: tableUserSchema().Key, Indexes: []table.Index[tableUser]{{Name: "", Key: tableUserSchema().Key}}},
		{Name: "x", Key: tableUserSchema().Key, Indexes: []table.Index[tableUser]{{Name: "a", Key: tableUserSchema().Key}, {Name: "a", Key: tableUserSchema().Key}}},
	} {
		if _, err := table.New(db, s); err == nil {
			t.Errorf("schema %+v accepted", s)
		}
	}

	// A bucket with other data is not taken over.
	db.Update(func(tx *kv.Tx) error {
		b, _ := tx.CreateBucket("plain")
		return b.Put([]byte("k"), []byte("v"))
	})
	s := tableUserSchema()
	s.Name = "plain"
	if _, err := table.New(db, s); err == nil {
		t.Error("New took over a plain bucket")
	}
}

func TestTableSchemaChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	db := tableOpenDB(t, path, nil)
	s := tableUserSchema()
	s.Indexes = s.Indexes[1:] // group, tag
	c := tableNew(t, db, s)
	db.Update(func(tx *kv.Tx) error {
		for i, e := range []string{"a", "b", "a"} {
			if err := c.Put(tx, tableUser{ID: fmt.Sprint(i), Email: e, Group: "g", Tags: []string{"t"}}); err != nil {
				return err
			}
		}
		return nil
	})
	before := tableDump(t, db)

	// Adding a unique index the records break fails and changes nothing.
	_, err := table.New(db, tableUserSchema())
	if !errors.Is(err, table.ErrDuplicate) {
		t.Fatalf("unique index over duplicates: %v", err)
	}
	if tableDump(t, db) != before {
		t.Fatal("failed New changed the bucket")
	}

	// As a non-unique index it builds.
	s2 := tableUserSchema()
	s2.Indexes[0].Unique = false
	c2 := tableNew(t, db, s2)
	tableMustCheck(t, db, c2)
	if got := strings.Join(tableIDs(t, db, c2, table.Query{Index: "email", Value: []byte("a")}), " "); got != "0 2" {
		t.Fatalf("built index: %q", got)
	}

	// Fix the duplicate, then make it unique: the index is rebuilt.
	db.Update(func(tx *kv.Tx) error { return c2.Put(tx, tableUser{ID: "2", Email: "c", Group: "g"}) })
	c3 := tableNew(t, db, tableUserSchema())
	tableMustCheck(t, db, c3)
	if err := db.Update(func(tx *kv.Tx) error { return c3.Put(tx, tableUser{ID: "9", Email: "a"}) }); !errors.Is(err, table.ErrDuplicate) {
		t.Fatalf("rebuilt unique index: %v", err)
	}

	// A unique index does not go without a migration: this may be an older
	// version of the program.
	s4 := tableUserSchema()
	s4.Indexes = nil
	before = tableDump(t, db)
	for _, old := range []table.Schema[tableUser]{s, s2, s4} {
		if _, err := table.New(db, old); !errors.Is(err, table.ErrNewerSchema) {
			t.Fatalf("schema without the unique index: %v", err)
		}
	}
	if tableDump(t, db) != before {
		t.Fatal("the refused schemas changed the bucket")
	}

	// Dropping indexes removes their entries.
	same := []table.Migration{func(data []byte) ([]byte, error) { return data, nil }}
	s4.Migrations = same
	c4 := tableNew(t, db, s4)
	tableMustCheck(t, db, c4)
	if got := tableDump(t, db); strings.Contains(got, `"i`) {
		t.Fatalf("dropped index entries remain:\n%s", got)
	}
	// And all come back.
	s5 := tableUserSchema()
	s5.Migrations = same
	c5 := tableNew(t, db, s5)
	tableMustCheck(t, db, c5)
	if got := strings.Join(tableIDs(t, db, c5, table.Query{Index: "tag"}), " "); got != "0 1" {
		t.Fatalf("tag index after re-adding: %q", got)
	}

	// Read-only: an up-to-date collection opens, a stale one does not.
	db.Close()
	ro := tableOpenDB(t, path, &kv.Options{ReadOnly: true})
	cr := tableNew(t, ro, s5)
	if got := strings.Join(tableIDs(t, ro, cr, table.Query{Index: "email"}), " "); got != "0 1 2" {
		t.Fatalf("read-only query: %q", got)
	}
	// A schema that lacks some stored indexes reads fine; one with a new
	// index needs a write.
	s.Migrations = same
	if _, err := table.New(ro, s); err != nil {
		t.Fatalf("subset schema on a read-only DB: %v", err)
	}
	s6 := tableUserSchema()
	s6.Migrations = same
	s6.Indexes = append(s6.Indexes, table.Index[tableUser]{Name: "new", Key: s6.Key})
	if _, err := table.New(ro, s6); !errors.Is(err, kv.ErrReadOnly) {
		t.Fatalf("stale schema on a read-only DB: %v", err)
	}
}

type tableV0 struct {
	Name string
}

type tableV2 struct {
	ID   string
	Name string
	Age  int
}

func TestTableMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	db := tableOpenDB(t, path, nil)
	c0 := tableNew(t, db, table.Schema[tableV0]{Name: "people", Key: func(p tableV0) []byte { return []byte(p.Name) }})
	db.Update(func(tx *kv.Tx) error {
		for _, n := range []string{"ann", "bob", "cy", "dropme"} {
			if err := c0.Put(tx, tableV0{Name: n}); err != nil {
				return err
			}
		}
		return nil
	})
	codec := table.JSON[map[string]any]{}
	// v1: JSON instead of CBOR, adds Age; v2: the key becomes "id-"+name.
	cbor0 := table.CBOR[tableV0]{}
	migs := []table.Migration{
		func(data []byte) ([]byte, error) {
			var p tableV0
			if err := cbor0.Unmarshal(data, &p); err != nil {
				return nil, err
			}
			if p.Name == "dropme" {
				return nil, nil
			}
			return codec.Marshal(map[string]any{"Name": p.Name, "Age": len(p.Name)})
		},
		func(data []byte) ([]byte, error) {
			var m map[string]any
			if err := codec.Unmarshal(data, &m); err != nil {
				return nil, err
			}
			m["ID"] = "id-" + m["Name"].(string)
			return codec.Marshal(m)
		},
	}
	s := table.Schema[tableV2]{
		Name:       "people",
		Key:        func(p tableV2) []byte { return []byte(p.ID) },
		Codec:      table.JSON[tableV2]{},
		Migrations: migs,
		Indexes:    []table.Index[tableV2]{{Name: "age", Key: func(p tableV2) []byte { return table.Int64(int64(p.Age)) }}},
	}

	// A failing migration leaves everything as it was.
	bad := s
	bad.Migrations = []table.Migration{migs[0], func([]byte) ([]byte, error) { return nil, errors.New("nope") }}
	if _, err := table.New(db, bad); err == nil {
		t.Fatal("failing migration succeeded")
	}
	if _, err := table.New(db, table.Schema[tableV0]{Name: "people", Key: func(p tableV0) []byte { return []byte(p.Name) }}); err != nil {
		t.Fatalf("v0 schema after failed migration: %v", err)
	}

	c2 := tableNew(t, db, s)
	tableMustCheck(t, db, c2)
	var got []string
	db.View(func(tx *kv.Tx) error {
		for p, err := range c2.Find(tx, table.Query{Index: "age", Reverse: true}) {
			if err != nil {
				return err
			}
			got = append(got, fmt.Sprintf("%s/%s/%d", p.ID, p.Name, p.Age))
		}
		return nil
	})
	if strings.Join(got, " ") != "id-bob/bob/3 id-ann/ann/3 id-cy/cy/2" {
		t.Fatalf("migrated: %v", got)
	}

	// The old program now refuses the file.
	if _, err := table.New(db, table.Schema[tableV0]{Name: "people", Key: func(p tableV0) []byte { return []byte(p.Name) }}); !errors.Is(err, table.ErrNewerSchema) {
		t.Fatalf("old schema on new file: %v", err)
	}
	// Opening again runs nothing.
	before := tableDump(t, db, "people")
	tableNew(t, db, s)
	if tableDump(t, db, "people") != before {
		t.Fatal("reopening changed the collection")
	}
}

func TestTableKeyOrder(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for range 2000 {
		a, b := rng.Int63()-rng.Int63(), rng.Int63()-rng.Int63()
		if (a < b) != (bytes.Compare(table.Int64(a), table.Int64(b)) < 0) {
			t.Fatalf("Int64 %d %d", a, b)
		}
		fa, fb := rng.NormFloat64()*1e6, rng.NormFloat64()
		if (fa < fb) != (bytes.Compare(table.Float64(fa), table.Float64(fb)) < 0) {
			t.Fatalf("Float64 %v %v", fa, fb)
		}
		ta, tb := time.Unix(a/4, rng.Int63n(1e9)), time.Unix(b/4, rng.Int63n(1e9))
		if ta.Before(tb) != (bytes.Compare(table.Time(ta), table.Time(tb)) < 0) {
			t.Fatalf("Time %v %v", ta, tb)
		}
		pa, pb := tableRandBytes(rng), tableRandBytes(rng)
		qa, qb := tableRandBytes(rng), tableRandBytes(rng)
		want := bytes.Compare(pa, pb)
		if want == 0 {
			want = bytes.Compare(qa, qb)
		}
		if got := bytes.Compare(table.Tuple(pa, qa), table.Tuple(pb, qb)); got != want {
			t.Fatalf("Tuple(%q,%q) vs Tuple(%q,%q): %d, want %d", pa, qa, pb, qb, got, want)
		}
		if bytes.HasPrefix(table.Tuple(pb, qb), table.Tuple(pa)) != bytes.Equal(pa, pb) {
			t.Fatalf("Tuple prefix %q %q", pa, pb)
		}
	}
	if bytes.Compare(table.Float64(-0.0), table.Float64(0)) > 0 {
		t.Fatal("Float64 -0 > 0")
	}
}

func tableRandBytes(rng *rand.Rand) []byte {
	b := make([]byte, rng.Intn(4))
	for i := range b {
		b[i] = []byte{0, 1, 0xFF, 'a'}[rng.Intn(4)]
	}
	return b
}

func TestTableCheckFindsDamage(t *testing.T) {
	for _, damage := range []string{"drop entry", "extra entry", "drop record", "foreign index"} {
		db := tableOpenDB(t, "", nil)
		c := tableNew(t, db, tableUserSchema())
		db.Update(func(tx *kv.Tx) error {
			return c.Put(tx, tableUser{ID: "a", Email: "a@", Group: "g", Tags: []string{"t"}})
		})
		db.Update(func(tx *kv.Tx) error {
			b, _ := tx.Bucket("users")
			var idx [][]byte
			for kv := range b.Scan([]byte("i"), []byte("j")) {
				idx = append(idx, kv[0])
			}
			switch damage {
			case "drop entry":
				return b.Delete(idx[len(idx)-1])
			case "extra entry":
				return b.Put(append(idx[len(idx)-1][:2:2], table.Tuple([]byte("zz"))...), nil)
			case "drop record":
				return b.Delete([]byte("ra"))
			default:
				return b.Put([]byte("i\x7fx"), nil)
			}
		})
		err := db.View(func(tx *kv.Tx) error { return c.Check(tx) })
		if !errors.Is(err, table.ErrInconsistent) {
			t.Errorf("%s: Check = %v", damage, err)
		}
		if damage == "drop record" {
			err := db.View(func(tx *kv.Tx) error {
				for _, err := range c.Find(tx, table.Query{Index: "tag"}) {
					return err
				}
				return nil
			})
			if !errors.Is(err, table.ErrInconsistent) {
				t.Errorf("Find over a dangling entry: %v", err)
			}
		}
	}
}

// TestTableMigrationMovesKeys checks that key-changing migrations do not
// depend on key order: a record may take a key another record had before
// the migration, and only a collision in the final key set fails.
func TestTableMigrationMovesKeys(t *testing.T) {
	codec := table.JSON[tableV0]{}
	v0 := table.Schema[tableV0]{Name: "k", Key: func(p tableV0) []byte { return []byte(p.Name) }, Codec: codec}
	addB := func(data []byte) ([]byte, error) {
		var p tableV0
		if err := codec.Unmarshal(data, &p); err != nil {
			return nil, err
		}
		p.Name += "b"
		return codec.Marshal(p)
	}
	for _, tc := range []struct {
		names []string
		mig   table.Migration
		want  string // "" means the migration must fail
	}{
		{[]string{"a", "ab"}, addB, "ab abb"},
		{[]string{"x", "a", "ab", "abb"}, addB, "ab abb abbb xb"},
		{[]string{"a", "ab"}, func(data []byte) ([]byte, error) { // both become "ab"
			var p tableV0
			if err := codec.Unmarshal(data, &p); err != nil {
				return nil, err
			}
			p.Name = "ab"
			return codec.Marshal(p)
		}, ""},
		{[]string{"a", "ab"}, func(data []byte) ([]byte, error) { // "a" moves onto the staying "ab"
			var p tableV0
			if err := codec.Unmarshal(data, &p); err != nil {
				return nil, err
			}
			if p.Name == "a" {
				p.Name = "ab"
			}
			return codec.Marshal(p)
		}, ""},
	} {
		db := tableOpenDB(t, "", nil)
		c0 := tableNew(t, db, v0)
		if err := db.Update(func(tx *kv.Tx) error {
			for _, n := range tc.names {
				if err := c0.Put(tx, tableV0{Name: n}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		before := tableDump(t, db, "k")
		s := v0
		s.Migrations = []table.Migration{tc.mig}
		c, err := table.New(db, s)
		if tc.want == "" {
			if err == nil {
				t.Errorf("%v: colliding migration succeeded", tc.names)
			} else if tableDump(t, db, "k") != before {
				t.Errorf("%v: failed migration changed the collection", tc.names)
			}
			continue
		}
		if err != nil {
			t.Errorf("%v: %v", tc.names, err)
			continue
		}
		tableMustCheck(t, db, c)
		var got []string
		db.View(func(tx *kv.Tx) error {
			for p, err := range c.Find(tx, table.Query{}) {
				if err != nil {
					return err
				}
				got = append(got, p.Name)
			}
			return nil
		})
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%v: got %v, want %s", tc.names, got, tc.want)
		}
	}
}

// TestTableQueryBoundsStayInPrefix checks that Start, End and Value never
// widen the range Prefix selects, on the primary key and on an index.
func TestTableQueryBoundsStayInPrefix(t *testing.T) {
	db := tableOpenDB(t, "", nil)
	c := tableNew(t, db, table.Schema[tableUser]{
		Name: "users",
		Key:  func(u tableUser) []byte { return []byte(u.ID) },
		Indexes: []table.Index[tableUser]{
			{Name: "email", Key: func(u tableUser) []byte { return []byte(u.Email) }},
		},
	})
	ids := []string{"a", "t", "u1", "u2", "u3", "u2x", "v", "x1", "zz"}
	if err := db.Update(func(tx *kv.Tx) error {
		for _, id := range ids {
			if err := c.Put(tx, tableUser{ID: id, Email: id}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, idx := range []string{"", "email"} {
		for _, tc := range []struct {
			q    table.Query
			want string
		}{
			{table.Query{Prefix: []byte("u"), Start: []byte("a")}, "u1 u2 u2x u3"},
			{table.Query{Prefix: []byte("u"), Start: []byte("u2")}, "u2 u2x u3"},
			{table.Query{Prefix: []byte("u2"), End: []byte("z")}, "u2 u2x"},
			{table.Query{Prefix: []byte("u"), End: []byte("u2x")}, "u1 u2"},
			{table.Query{Prefix: []byte("u"), Value: []byte("x1")}, ""},
			{table.Query{Prefix: []byte("u"), Value: []byte("u3")}, "u3"},
			{table.Query{Prefix: []byte("u"), Start: []byte("a"), End: []byte("z"), Reverse: true}, "u3 u2x u2 u1"},
		} {
			q := tc.q
			q.Index = idx
			if got := strings.Join(tableIDs(t, db, c, q), " "); got != tc.want {
				t.Errorf("index %q %+v: got %q, want %q", idx, tc.q, got, tc.want)
			}
		}
	}
}
