package sysproxy

import (
	"bytes"
	"encoding/binary"
	"unicode/utf8"
)

// This file reads dconf databases: GVDB files (GLib's "GVariant
// database"), whose values are serialized GVariants. Only what GNOME's
// proxy settings need is decoded: the types s, b, i and as, in
// little-endian files (dconf writes the machine's byte order, and every
// platform this package builds for is little-endian).
//
// Layout (GLib gvdb-format.h): a 24-byte header ("GVariant", version,
// options, root pointer); a hash table is a header (bloom word count,
// bucket count), the bloom words, the buckets and then 24-byte items
// (hash, parent, key start, key size, type, unused, value pointer). An
// item's full name is the keys of its parent chain joined, so dconf's
// "/system/proxy/mode" is the items "/", "system/", "proxy/" and "mode".
// The hash and buckets are not used: every item's full name is indexed
// once when the table is opened, which cannot be fooled by a damaged
// hash and keeps a lookup from scanning the items.

// maxDconfFile bounds one dconf database read; a user's database is a
// few kilobytes.
const maxDconfFile = 4 << 20

// gvdbMaxDepth bounds an item's parent chain; dconf paths are a few
// levels deep.
const gvdbMaxDepth = 64

// gvdbMaxStrings bounds the elements of an "as" value.
const gvdbMaxStrings = 4096

const gvdbNoParent = 0xffffffff

// gvdbMaxItems bounds the items of one table. A real dconf database
// holds hundreds; a 4 MiB file could hold 170000.
const gvdbMaxItems = 1 << 16

// gvdbMaxName bounds an item's full name; longer names are left out of
// the index (no dconf key is that long).
const gvdbMaxName = 512

// gvdbMaxNameBytes bounds the bytes of all the full names of one table,
// so a hostile file cannot make the index large.
const gvdbMaxNameBytes = 4 << 20

// gvdbTable is one hash table of a GVDB file.
type gvdbTable struct {
	data  []byte         // the whole file
	items []byte         // the table's items, 24 bytes each
	index map[string]int // full name to the first item with that name
}

// gvdbOpen returns the root table of a GVDB file, or false when data is
// not a little-endian GVDB file.
func gvdbOpen(data []byte) (gvdbTable, bool) {
	if len(data) < 24 || string(data[:8]) != "GVariant" || le32(data[8:]) != 0 {
		return gvdbTable{}, false
	}
	return gvdbHash(data, le32(data[16:]), le32(data[20:]))
}

func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// gvdbHash returns the hash table at data[start:end], with its names
// indexed once so a lookup does not scan the items.
func gvdbHash(data []byte, start, end uint32) (gvdbTable, bool) {
	if start > end || uint64(end) > uint64(len(data)) || end-start < 8 || start%4 != 0 {
		return gvdbTable{}, false
	}
	t := data[start:end]
	off := 8 + 4*uint64(le32(t)&(1<<27-1)) + 4*uint64(le32(t[4:]))
	if off > uint64(len(t)) || (uint64(len(t))-off)%24 != 0 || (uint64(len(t))-off)/24 > gvdbMaxItems {
		return gvdbTable{}, false
	}
	tbl := gvdbTable{data: data, items: t[off:]}
	if !tbl.buildIndex() {
		return gvdbTable{}, false
	}
	return tbl, true
}

func (t gvdbTable) n() int { return len(t.items) / 24 }

// item returns item i's key, parent, type and value. The key is not
// copied.
func (t gvdbTable) item(i int) (key []byte, parent uint32, typ byte, val []byte, ok bool) {
	it := t.items[24*i : 24*i+24]
	ks, kn := uint64(le32(it[8:])), uint64(binary.LittleEndian.Uint16(it[12:]))
	if ks+kn > uint64(len(t.data)) {
		return nil, 0, 0, nil, false
	}
	vs, ve := uint64(le32(it[16:])), uint64(le32(it[20:]))
	if vs <= ve && ve <= uint64(len(t.data)) {
		val = t.data[vs:ve]
	}
	return t.data[ks : ks+kn], le32(it[4:]), it[14], val, true
}

// buildIndex maps each item's full name (the keys of its parent chain,
// root first) to the item. Items with a broken key, a parent out of
// range, a cycle, a chain deeper than gvdbMaxDepth or a name longer than
// gvdbMaxName are left out; the ancestors of an over-deep item within the
// limits stay. The walk is bounded by the visiting state, the depth limit
// applies when the chain is named. It reports false when the names would take
// more than gvdbMaxNameBytes.
func (t *gvdbTable) buildIndex() bool {
	const (
		unknown = iota
		visiting
		named
		bad
	)
	n := t.n()
	state := make([]uint8, n)
	depth := make([]uint8, n)
	names := make([]string, n)
	t.index = make(map[string]int, n)
	total := 0
	var chain []int
	for i := range n {
		// Walk up to an item already resolved or the root.
		chain = chain[:0]
		cur := i
		base, baseDepth, ok := "", 0, true
		for {
			switch state[cur] {
			case named:
				base, baseDepth = names[cur], int(depth[cur])
			case bad, visiting:
				ok = false
			default:
				state[cur] = visiting
				chain = append(chain, cur)
				_, parent, _, _, good := t.item(cur)
				switch {
				case !good:
					ok = false
				case parent == gvdbNoParent:
				case uint64(parent) >= uint64(n):
					ok = false
				default:
					cur = int(parent)
					continue
				}
			}
			break
		}
		// Name the chain from the top down.
		for k := len(chain) - 1; k >= 0; k-- {
			j := chain[k]
			key, _, _, _, _ := t.item(j)
			if !ok || baseDepth+1 > gvdbMaxDepth || len(base)+len(key) > gvdbMaxName {
				ok = false
				state[j] = bad
				continue
			}
			base, baseDepth = base+string(key), baseDepth+1
			if total += len(base); total > gvdbMaxNameBytes {
				return false
			}
			names[j], depth[j], state[j] = base, uint8(baseDepth), named
			if _, dup := t.index[base]; !dup || j < t.index[base] {
				t.index[base] = j
			}
		}
	}
	return true
}

// find returns the type and value bytes of the item named name.
func (t gvdbTable) find(name string) (typ byte, val []byte, ok bool) {
	i, ok := t.index[name]
	if !ok {
		return 0, nil, false
	}
	_, _, typ, val, _ = t.item(i)
	return typ, val, true
}

// value returns the GVariant held by the 'v' item named name: its type
// string and serialized bytes.
func (t gvdbTable) value(name string) (typ string, b []byte, ok bool) {
	ityp, val, ok := t.find(name)
	if !ok || ityp != 'v' {
		return "", nil, false
	}
	// A variant is the child's bytes, a NUL and the child's type string,
	// which holds no NUL.
	i := bytes.LastIndexByte(val, 0)
	if i < 0 {
		return "", nil, false
	}
	return string(val[i+1:]), val[:i], true
}

// table returns the hash table held by the 'H' item named name, such as
// a dconf system database's ".locks".
func (t gvdbTable) table(name string) (gvdbTable, bool) {
	i, ok := t.index[name]
	if !ok {
		return gvdbTable{}, false
	}
	it := t.items[24*i : 24*i+24]
	if it[14] != 'H' {
		return gvdbTable{}, false
	}
	return gvdbHash(t.data, le32(it[16:]), le32(it[20:]))
}

// has reports whether the table has an item named name.
func (t gvdbTable) has(name string) bool {
	_, _, ok := t.find(name)
	return ok
}

// gvString decodes a serialized "s": UTF-8 text and a NUL.
func gvString(b []byte) (string, bool) {
	if len(b) == 0 || b[len(b)-1] != 0 {
		return "", false
	}
	b = b[:len(b)-1]
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return "", false
	}
	return string(b), true
}

// gvBool decodes a serialized "b".
func gvBool(b []byte) (bool, bool) {
	if len(b) != 1 || b[0] > 1 {
		return false, false
	}
	return b[0] == 1, true
}

// gvInt32 decodes a serialized "i".
func gvInt32(b []byte) (int32, bool) {
	if len(b) != 4 {
		return 0, false
	}
	return int32(le32(b)), true
}

// gvStrings decodes a serialized "as": the strings one after another,
// then a table of their end offsets, each as wide as the container's
// size needs (1, 2, 4 or 8 bytes).
func gvStrings(b []byte) ([]string, bool) {
	n := uint64(len(b))
	if n == 0 {
		return nil, true
	}
	var w uint64
	switch {
	case n <= 0xff:
		w = 1
	case n <= 0xffff:
		w = 2
	case n <= 0xffffffff:
		w = 4
	default:
		w = 8
	}
	off := func(at uint64) uint64 {
		var v uint64
		for k := range w {
			v |= uint64(b[at+k]) << (8 * k)
		}
		return v
	}
	if n < w {
		return nil, false
	}
	table := off(n - w)
	if table > n || (n-table)%w != 0 || (n-table)/w > gvdbMaxStrings {
		return nil, false
	}
	var out []string
	start := uint64(0)
	for at := table; at < n; at += w {
		end := off(at)
		if end < start || end > table {
			return nil, false
		}
		s, ok := gvString(b[start:end])
		if !ok {
			return nil, false
		}
		out = append(out, s)
		start = end
	}
	return out, true
}
