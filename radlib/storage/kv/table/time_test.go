package table_test

import (
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/cbor"
	"git.radon.win/radon/radgo/radlib/storage/kv"
	"git.radon.win/radon/radgo/radlib/storage/kv/table"
)

type timeRec struct {
	ID   uint64
	At   time.Time
	Seen []time.Time
	Done map[string]*time.Time
}

func timeSchema() table.Schema[timeRec] {
	return table.Schema[timeRec]{
		Name: "times",
		Key:  func(r timeRec) []byte { return table.Uint64(r.ID) },
		Indexes: []table.Index[timeRec]{
			{Name: "at", Unique: true, Key: func(r timeRec) []byte { return table.Time(r.At) }},
		},
	}
}

func timeRecord(i int) timeRec {
	zone := []*time.Location{time.UTC, time.Local, time.FixedZone("", 5*3600+1800)}[i%3]
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, zone).Add(time.Duration(i) * 1_000_003_117)
	done := at.Add(2)
	return timeRec{ID: uint64(i + 1), At: at, Seen: []time.Time{at.Add(1)}, Done: map[string]*time.Time{"x": &done}}
}

// TestTableTimes: a record is found by its own time, and every time in it
// comes back to the nanosecond.
func TestTableTimes(t *testing.T) {
	db := tableOpenDB(t, "", &kv.Options{NoSync: true})
	c := tableNew(t, db, timeSchema())
	const n = 1000
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Update(func(tx *kv.Tx) error {
		for i := range n {
			if err := c.Put(tx, timeRecord(i)); err != nil {
				return err
			}
		}
		return nil
	}))
	missed, changed := 0, 0
	must(db.View(func(tx *kv.Tx) error {
		for i := range n {
			want := timeRecord(i)
			got, ok, err := c.GetBy(tx, "at", table.Time(want.At))
			if err != nil {
				return err
			}
			if !ok {
				missed++
				continue
			}
			_, a := got.At.Zone()
			_, b := want.At.Zone()
			if !got.At.Equal(want.At) || a != b || !got.Seen[0].Equal(want.Seen[0]) || !got.Done["x"].Equal(*want.Done["x"]) {
				changed++
			}
		}
		return nil
	}))
	if missed != 0 || changed != 0 {
		t.Errorf("of %d records, %d were not found by their time and %d came back changed", n, missed, changed)
	}
	tableMustCheck(t, db, c)

	// What cannot be written is refused, and nothing changes.
	for _, at := range []time.Time{
		time.Date(-1, 12, 31, 0, 0, 0, 0, time.UTC),
		time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("", 25*3600)),
	} {
		must(db.Update(func(tx *kv.Tx) error {
			if err := c.Put(tx, timeRec{ID: n + 1, At: at}); err == nil {
				return fmt.Errorf("Put took %v", at)
			}
			return nil
		}))
	}
	tableMustCheck(t, db, c)
}

// numberTimes writes times as CBOR numbers, as the default codec did before.
type numberTimes struct{ table.CBOR[timeRec] }

func (numberTimes) Marshal(r timeRec) ([]byte, error) { return cbor.Marshal(r) }

// TestTableTimesAsNumbers: records whose times are numbers still read, keep
// their index entries, and can be replaced and deleted.
func TestTableTimesAsNumbers(t *testing.T) {
	db := tableOpenDB(t, "", nil)
	s := timeSchema()
	s.Codec = numberTimes{}
	old := tableNew(t, db, s)
	const n = 50
	if err := db.Update(func(tx *kv.Tx) error {
		for i := range n {
			if err := old.Put(tx, timeRecord(i)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	c := tableNew(t, db, timeSchema())
	tableMustCheck(t, db, c)
	if err := db.Update(func(tx *kv.Tx) error {
		for i := range n {
			want := timeRecord(i)
			got, ok, err := c.Get(tx, table.Uint64(want.ID))
			if err != nil || !ok {
				return fmt.Errorf("record %d: %v %v", i, ok, err)
			}
			if got.At.Sub(want.At).Abs() > time.Microsecond || got.Done["x"].Sub(*want.Done["x"]).Abs() > time.Microsecond {
				return fmt.Errorf("record %d: at %v, want %v", i, got.At, want.At)
			}
			if _, ok, err := c.GetBy(tx, "at", table.Time(got.At)); err != nil || !ok {
				return fmt.Errorf("record %d by time: %v %v", i, ok, err)
			}
			if i%2 == 0 {
				err = c.Put(tx, want)
			} else {
				err = c.Delete(tx, table.Uint64(want.ID))
			}
			if err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	tableMustCheck(t, db, c)
}
