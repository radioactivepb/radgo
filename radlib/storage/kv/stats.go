package kv

// Stats describes the database file and its free space.
type Stats struct {
	// PageSize is the size of a page in bytes.
	PageSize int
	// Pages is the number of pages the database uses, its two meta pages
	// included; Size is the same in bytes.
	Pages uint64
	Size  int64
	// FreePages are pages the next write transaction can reuse.
	FreePages uint64
	// PendingPages are pages freed by commits but still seen by an open read
	// transaction; they become free when it ends.
	PendingPages uint64
	// FreeListPages are the pages that hold the list of free pages.
	FreeListPages uint64
	// TxID is the number of the last committed transaction.
	TxID uint64
	// ReadTxs is the number of open read transactions.
	ReadTxs int
}

// Stats returns the database's page counts. It reads only memory and does
// not wait for a write transaction. The file does not shrink when pages are
// freed: (FreePages+PendingPages+FreeListPages)*PageSize bytes are free
// space that new data reuses and that CompactTo leaves out.
func (db *DB) Stats() Stats {
	db.mu.Lock()
	defer db.mu.Unlock()
	s := Stats{PageSize: db.ps, Pages: uint64(db.m.high), TxID: db.m.txid,
		FreePages: uint64(len(db.free)), FreeListPages: uint64(len(db.flPages))}
	s.Size = int64(s.Pages) * int64(db.ps)
	oldest := db.minReader()
	for t, pages := range db.pending {
		if t <= oldest {
			s.FreePages += uint64(len(pages))
		} else {
			s.PendingPages += uint64(len(pages))
		}
	}
	for t, pages := range db.flOld {
		if db.readers[t] == 0 {
			s.FreePages += uint64(len(pages))
		} else {
			s.PendingPages += uint64(len(pages))
		}
	}
	for _, n := range db.readers {
		s.ReadTxs += n
	}
	return s
}
