// Package kv is an embedded, single-file, crash-safe key-value store.
//
// A database holds named buckets, each an ordered map from byte-string keys
// to byte-string values. Reads and writes happen in transactions: any number
// of read transactions run alongside one write transaction, each read
// transaction sees a consistent snapshot, and a commit is atomic and durable.
//
//	db, err := kv.Open("app.db", nil)
//	if err != nil { ... }
//	defer db.Close()
//
//	err = db.Update(func(tx *kv.Tx) error {
//		b, err := tx.CreateBucketIfNotExists("users")
//		if err != nil { return err }
//		return b.Put([]byte("ada"), []byte("lovelace"))
//	})
//
//	err = db.View(func(tx *kv.Tx) error {
//		b, err := tx.Bucket("users")
//		if err != nil { return err }
//		for kv, err := range b.Scan([]byte("a"), []byte("b")) { // keys in [a, b)
//			if err != nil { return err }
//			fmt.Printf("%s %s\n", kv[0], kv[1])
//		}
//		return nil
//	})
//
// # How it works
//
// The file is an array of pages (4096 bytes by default). Buckets are
// copy-on-write B+trees: a write never changes a page that a committed
// version of the database uses, it writes new pages and, at commit, switches
// to them by writing one of two meta pages. Each meta page and each other
// page carries a CRC-32C, so a torn or lost write is detected. A commit
// writes the new pages, syncs the file, writes the meta page (the one the
// previous commit did not use), and syncs again. A crash at any point leaves
// the previous meta page, and with it the previous version of the database,
// intact; the newer meta page wins only if it is complete and its checksum
// is right. If the meta page write or the sync after it fails, the commit
// may or may not be on disk, so the DB refuses further writes until it is
// closed and opened again (see Tx.Commit).
//
// Pages freed by a commit are reused after no read transaction can still see
// them, and the list of free pages is itself kept in the file. A read
// transaction that stays open for long keeps old pages from being reused, so
// the file grows while it is. The file never shrinks; Stats reports its
// free pages and DB.CompactTo writes a copy without them.
//
// # Ids, backups and compaction
//
// Bucket.NextSequence hands out auto-increment ids, kept with the bucket.
// Tx.WriteTo writes the snapshot a transaction sees as a database file to
// any io.Writer, and DB.Backup writes one to a file, while writes go on.
// DB.CompactTo writes a copy with the same contents and no free pages;
// swap it in after Close. Backup and CompactTo write through a temporary
// file that is synced and renamed into place, so a crash never leaves a
// partial copy under the target name.
//
// A bucket that has used NextSequence is stored in a form kv before 2.1.0
// does not read: such a file opens there and its other buckets work, but
// opening that bucket reports a CorruptError, DeleteBucket on it fails,
// and DB.Check fails for the whole file. Files whose buckets never used
// it are unchanged.
//
// The file is locked (flock on Unix, LockFileEx on Windows): one process may
// open it for writing, or several for reading (ReadOnly); Open fails at once
// with ErrLocked otherwise, and also when the same process already has it
// open. On js/wasm, wasip1, plan9, Solaris (but not illumos) and AIX the file
// is not locked, so the caller must make sure only one process opens it for
// writing.
//
// # Limits
//
// Keys are 1 to PageSize/8 bytes (512 by default). Values are up to 2 GiB;
// those over PageSize/4 bytes go to overflow pages. Bucket names are 1 to
// 255 bytes and no longer than a key (64 bytes with 512-byte pages). They
// are one level deep; there are no nested buckets. Values and keys
// returned by Get, Cursor and Scan are copies. A Tx and the objects made
// from it are for one goroutine; the DB is safe for concurrent use.
//
// # Cost
//
// Every commit rewrites the pages on the path from each changed leaf to the
// root and the free list, so many small writes are best batched into one
// transaction. The free list is rewritten whole at every commit, which makes
// a database with millions of free pages commit slowly; Check lists them.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package kv
