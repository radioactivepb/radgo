package kv

import (
	"encoding/binary"
	"fmt"
	"sort"
)

// Commit makes the transaction's changes durable and visible to
// transactions that begin afterwards. On error the transaction is rolled
// back and the database is as it was, with one exception: if writing the
// meta page or the sync after it fails, the commit may or may not be on
// disk (a failed fsync does not take back the write). The DB then refuses
// further write transactions: Begin(true), Update and Commit return an
// error that wraps the original one, and the caller must Close and Open the
// database again, which reads whichever version the file holds. Read
// transactions still work and see the database as before the commit.
func (tx *Tx) Commit() (err error) {
	if tx.done {
		return ErrClosed
	}
	if tx.db.closed.Load() {
		tx.finish()
		return ErrClosed
	}
	if !tx.writable {
		tx.finish()
		return ErrReadOnly
	}
	defer func() {
		if err != nil {
			tx.finish()
		}
	}()
	db := tx.db

	// Record the new bucket roots in the catalog.
	names := make([]string, 0, len(tx.buckets))
	for n, b := range tx.buckets {
		if b.dirty && !b.deleted {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		b := tx.buckets[n]
		if err := tx.put(&tx.catalog, []byte(n), encodeCatalog(b.root, b.seq)); err != nil {
			return err
		}
	}

	old := tx.m
	db.mu.Lock()
	txid := old.txid + 1

	// The free list: everything free or pending, written to pages taken
	// from the free pool when there are any. Taking pages out of the pool
	// shortens the list, so go round until it fits.
	var other []pgid
	for t, p := range db.pending {
		if t != txid {
			other = append(other, p...)
		}
	}
	for _, p := range db.flOld {
		other = append(other, p...)
	}
	// The previous free list's pages are no longer needed once this commit
	// is durable, but are still reachable from the old meta until then.
	other = append(other, db.flPages...)
	db.mu.Unlock()
	perPage := (tx.ps() - hdrSize) / 8
	var fl []pgid
	for {
		n := len(tx.avail) + len(tx.reuse) + len(tx.freed) + len(other)
		if need := (n + perPage - 1) / perPage; len(fl) >= need {
			break
		}
		fl = append(fl, tx.alloc())
	}
	list := make([]pgid, 0, len(tx.avail)+len(tx.reuse)+len(tx.freed)+len(other))
	list = append(list, tx.avail...)
	list = append(list, tx.reuse...)
	list = append(list, tx.freed...)
	list = append(list, other...)
	sort.Slice(list, func(i, j int) bool { return list[i] < list[j] })
	npages := len(fl)

	pages := make(map[pgid][]byte, len(tx.dirty)+len(tx.raw)+npages)
	for id, n := range tx.dirty {
		buf, ok := n.encode(tx.ps())
		if !ok {
			return corruptf("page %d does not fit its page", id)
		}
		pages[id] = buf
	}
	for id, b := range tx.raw {
		pages[id] = b
	}
	for i, id := range fl {
		buf := make([]byte, tx.ps())
		buf[4] = ptFreelist
		chunk := list[min(len(list), i*perPage):min(len(list), (i+1)*perPage)]
		binary.LittleEndian.PutUint16(buf[6:], uint16(len(chunk)))
		if i+1 < len(fl) {
			binary.LittleEndian.PutUint64(buf[8:], uint64(fl[i+1]))
		}
		for j, p := range chunk {
			binary.LittleEndian.PutUint64(buf[hdrSize+8*j:], uint64(p))
		}
		seal(buf)
		pages[id] = buf
	}
	if _, ok := pages[tx.high-1]; !ok && tx.high > tx.m.high {
		// A page reserved and given back again was never written; make the
		// file at least as long as the meta page claims.
		pages[tx.high-1] = make([]byte, tx.ps())
	}
	if err := tx.flush(pages); err != nil {
		return err
	}
	if err := db.sync(); err != nil {
		return err
	}
	m := meta{pageSize: tx.ps(), txid: txid, catalog: tx.catalog,
		freePages: uint64(npages), high: tx.high}
	if npages > 0 {
		m.freeStart = fl[0]
	}
	// From here a failure leaves the file in doubt: the meta page may have
	// reached the disk. Reusing this commit's pages as free pages could then
	// overwrite a version a reopen would read, so stop all writes.
	if _, err := db.f.WriteAt(m.encode(tx.ps()), int64(txid%2)*int64(tx.ps())); err != nil {
		return db.fail(err)
	}
	if err := db.sync(); err != nil {
		return db.fail(err)
	}

	db.mu.Lock()
	db.m = m
	if len(db.flPages) > 0 {
		db.flOld[old.txid] = db.flPages
	}
	db.flPages = fl
	db.free = append(append([]pgid(nil), tx.avail...), tx.reuse...)
	sort.Slice(db.free, func(i, j int) bool { return db.free[i] < db.free[j] })
	if len(tx.freed) > 0 {
		db.pending[txid] = tx.freed
	}
	db.mu.Unlock()
	for id := range pages {
		db.forget(id)
	}
	for _, n := range tx.dirty {
		db.remember(n)
	}
	tx.finish()
	return nil
}

// fail marks the DB as unusable for writes after err, and returns the error
// that write transactions now get.
func (db *DB) fail(err error) error {
	err = fmt.Errorf("kv: commit failed after the commit point (the meta page write or the sync after it): %w: %w", ErrNeedsReopen, err)
	db.mu.Lock()
	db.failed = err
	db.mu.Unlock()
	return err
}

// flush writes pages, joining neighbours into single writes.
func (tx *Tx) flush(pages map[pgid][]byte) error {
	ids := make([]pgid, 0, len(pages))
	for id := range pages {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	ps := tx.ps()
	for i := 0; i < len(ids); {
		j := i + 1
		for j < len(ids) && ids[j] == ids[j-1]+1 && j-i < 64 {
			j++
		}
		buf := make([]byte, 0, (j-i)*ps)
		for _, id := range ids[i:j] {
			buf = append(buf, pages[id]...)
		}
		if _, err := tx.db.f.WriteAt(buf, int64(ids[i])*int64(ps)); err != nil {
			return err
		}
		i = j
	}
	return nil
}
