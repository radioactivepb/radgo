// Package table stores typed records in a storage/kv bucket, with
// secondary indexes that are kept in step with the records inside the same
// write transaction.
//
// A Schema names the bucket, says how to get a record's primary key, lists
// the indexes and picks a Codec (CBOR by default). New opens the
// collection; its methods then take the kv transaction to work in, so
// records, indexes and anything else the transaction changes commit or roll
// back together.
//
//	type Episode struct {
//		ID        uint64
//		Feed      string
//		Published time.Time
//		Tags      []string
//	}
//
//	episodes, err := table.New(db, table.Schema[Episode]{
//		Name: "episodes",
//		Key:  func(e Episode) []byte { return table.Uint64(e.ID) },
//		Indexes: []table.Index[Episode]{
//			{Name: "feed", Key: func(e Episode) []byte {
//				return table.Tuple([]byte(e.Feed), table.Time(e.Published))
//			}},
//			{Name: "tag", Keys: func(e Episode) [][]byte { ... }},
//		},
//	})
//
//	err = db.Update(func(tx *kv.Tx) error {
//		e.ID, err = episodes.NextSequence(tx)
//		if err != nil { return err }
//		return episodes.Put(tx, e)
//	})
//
//	err = db.View(func(tx *kv.Tx) error {
//		// The newest 20 episodes of one feed.
//		q := table.Query{Index: "feed", Prefix: table.Tuple([]byte(feed)), Reverse: true, Limit: 20}
//		for e, err := range episodes.Find(tx, q) { ... }
//	})
//
// There is no query language, no joins and no planner: a Query reads one
// index (or the primary key) over a range or a prefix, forwards or
// backwards, and Page splits the result into pages.
//
// # Keys
//
// Keys and index values are byte strings compared as bytes. Uint64, Int64,
// Float64 and Time encode numbers and times so that they sort as such, and
// Tuple joins several values into one that sorts part by part, so that an
// index on (room, time) can be read for one room in time order. A record
// whose index function returns nil is not in that index; Keys puts a record
// under several values (tags, albums). Primary keys may be up to
// PageSize/8 - 1 bytes (511 by default); an index entry holds the escaped
// value, and for an index that is not unique the primary key too, and must
// fit in PageSize/8 bytes.
//
// # Consistency
//
// Put reads the record it replaces and changes only the index entries that
// differ; Delete removes the record's entries. Both run in the caller's
// transaction, so a commit stores the record and its entries together, a
// rollback or crash drops both, and kv's commit makes this hold across power
// loss. The entries of a record are always computed from the record as the
// codec decodes it, so a codec that does not round-trip a field exactly (the
// name of a time's zone, say) cannot leave a stale entry behind. Index
// functions must be pure. Check verifies a collection.
//
// An index function sees a time.Time as the codec returns it, with CBOR in
// the offset from UTC that it was put with. One whose result depends on the
// zone, such as the day of a time, should choose it: t.UTC() or t.In(loc).
//
// # Schema changes
//
// Indexes are identified by name. When New finds a declared index that the
// file lacks, it builds it from the records; an index no longer declared is
// dropped; one that became unique is rebuilt. To change what an index holds,
// rename it. A unique index is given up, renamed or made one that is not
// unique only with one more migration; without one New fails with
// ErrNewerSchema, as it cannot tell an app that dropped the index from an
// older version that never had it. Record layouts change through Migrations: the
// schema version is their number, and New runs the missing ones on every
// stored record, then rebuilds the indexes. All this happens in one write
// transaction, so a failed migration or a unique index that the records
// violate leaves the file as it was. A file written by a schema with more
// migrations, or in a layout of a later version of this package, fails with
// ErrNewerSchema too.
//
// # Records that no longer decode
//
// A record that the codec cannot read, say after the type of a field was
// changed without a migration, makes the reads that reach it fail, and Put
// over it and Delete of it too, as its index entries are not known. New fails
// when it has to build an index or run a migration. The way out is one more
// Migration, which converts the record, or returns nil to drop it, and
// returns every other record as it is. All indexes are built anew then. Like
// every migration it has to stay in the list.
//
// Open each collection once for a DB. A second New with other indexes changes
// the file, and a Collection from before then writes and reads indexes that are
// not there any more.
//
// # Status
//
// Experimental: no app uses it yet; what New does with indexes it does not
// know, and the form of migrations, may change. The file layout may change
// too, but later versions read what this one writes.
//
// Checked with random operations against a Go map, and with a writer process
// that is killed again and again, also while it builds indexes and migrates
// records, and on a small disk that gets full (TestTableKill): on Linux, with
// tmpfs, ext4 and XFS. A real power cut was not tried; kv's own tests simulate
// them.
//
// The bucket layout is: 'r'+key for records, 'i'+id+value for index
// entries and 'm'... for the schema's own records. Later versions read what this
// one writes; tools should not build on more than that.
package table
