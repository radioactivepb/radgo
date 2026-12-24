package filesync

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"
)

// Each folder has a marker at its top: a small file with a name that changes
// with every sync that changes something. A folder without the right one is
// not the one that the last sync left: nothing is mounted there, or another
// drive, or an older copy. The name is all that counts, so that a rename
// changes the marker in one step.

// markText is for people who find the file.
const markText = "This file belongs to a folder sync. By its name the next sync knows that this is the\n" +
	"right folder and no older copy of it. Without it, that sync asks before it deletes files.\n"

// mark is what the state knows about the marker of a side.
type mark struct {
	// cur is what the folder certainly had, "" if it never had one, or notYet.
	// next was on its way in a run that was cut off: the folder has either.
	cur, next string
}

// notYet is expected in place of a marker as long as the folder that the state
// is about has none. No folder has it.
const notYet = "none"

// marks are those of both sides. In a batch, nil means no change.
type marks [2]*mark

// fits reports whether a folder with these markers is the one that the last
// sync left, as far as can be known.
func (m mark) fits(found []string) bool {
	return m.cur == "" || slices.Contains(found, m.cur) || m.next != "" && slices.Contains(found, m.next)
}

func markName(pair, id string) string { return reserved + pair + "-m" + id }

// cutMark returns the parts of a marker's name.
func cutMark(name string) (pair, id string, ok bool) {
	rest, ok := strings.CutPrefix(name, reserved)
	if !ok || len(rest) != 12+2+16 || rest[12:14] != "-m" {
		return "", "", false
	}
	pair, id = rest[:12], rest[14:]
	return pair, id, strings.Trim(pair+id, "0123456789abcdef") == ""
}

// isMarkFile reports whether a file is a marker, or what macOS keeps beside one
// on some drives (see tree.sidecars).
func isMarkFile(n node) bool {
	_, _, ok := cutMark(strings.TrimPrefix(n.name, "._"))
	return ok && n.kind == kindFile
}

// marksGone reports whether a folder lacks a marker that the plan saw there.
// On many drives the top folder always has the same number, so that this is
// all that tells a drive that was put in since from the one before.
func (r *run) marksGone(side Side, p *Plan) bool {
	return slices.ContainsFunc(p.found[side], func(id string) bool {
		_, err := r.trees[side].lstat(markName(r.s.st.pair, id))
		return errors.Is(err, fs.ErrNotExist)
	})
}

// changesFiles reports whether an older copy of one of the folders would be
// out of date after the plan.
func (p *Plan) changesFiles() bool {
	return !p.Recovery && slices.ContainsFunc(p.steps, func(st *step) bool {
		return !st.hidden || st.equal != [2]*item{}
	})
}

// marker brings the markers up to date during a run.
type marker struct {
	x      *executor
	p      *Plan
	id     string  // the new one
	have   [2]mark // the state
	change bool
}

func (x *executor) newMarker(p *Plan) *marker {
	var id [8]byte
	rand.Read(id[:])
	return &marker{x: x, p: p, id: hex.EncodeToString(id[:]), have: p.marks, change: p.changesFiles()}
}

// moves reports whether a side gets a new marker before the first step.
func (m *marker) moves(side Side) bool {
	return !m.p.Recovery && m.p.marked[side] && (m.change || m.have[side].cur == "")
}

// announce adds to the first commit which markers there will be. From then on
// a run that is cut off does no harm.
func (m *marker) announce() {
	for i, found := range m.p.found {
		h := &m.have[i]
		if !m.p.marked[i] && !m.p.Recovery && m.change {
			// From the first step on, the state is about this folder, and the
			// one that has the last marker is another one.
			m.x.batch.marks[i] = &mark{cur: notYet}
			continue
		}
		if !m.moves(Side(i)) || h.cur == "" {
			continue // nothing is expected there yet
		}
		if h.next != "" && slices.Contains(found, h.next) {
			// A power cut may still bring the one before it back.
			h.cur = h.next
			m.x.dirty(Side(i), "")
		}
		h.next = m.id
		n := *h
		m.x.batch.marks[i] = &n
	}
}

// begin changes the markers, before the first step changes a file. Else a
// copy of the folder from before this run would pass for the folder. It still
// does if the marker can be neither renamed nor written anew: a sync must not
// need a marker.
func (m *marker) begin() {
	for i := range m.p.found {
		if m.moves(Side(i)) {
			m.set(Side(i))
		}
	}
}

// end gives a marker to a folder that lacked the right one: from now on it is
// the one that belongs to the state. If the user did not agree to that, it
// has to be sure that nothing of its older state is left.
func (m *marker) end() {
	for i, fits := range m.p.marked {
		if fits || m.p.Recovery || !m.p.AllowDeletes && len(m.x.failed) > 0 {
			continue
		}
		if err := m.set(Side(i)); err != nil {
			if !m.p.AllowDeletes || !mayNotWrite(err) && !errors.Is(err, errors.ErrUnsupported) {
				// Perhaps it was just the wrong moment, as with a full disk.
				// The user is asked until there is a marker: else the next
				// other folder in this place would pass for this one.
				continue
			}
			// It can have none. The user is not to be asked each time.
			m.x.batch.marks[i] = &mark{}
		}
		for _, a := range m.p.elsewhere {
			if a.side == Side(i) {
				m.x.batch.delHeld = append(m.x.batch.delHeld, a)
			}
		}
	}
}

// set gives a side the new marker. The next commit writes that to the state,
// after it has made the name durable. If it cannot be done, the state goes on
// expecting what it did.
func (m *marker) set(side Side) error {
	t, to := m.x.trees[side], markName(m.x.s.st.pair, m.id)
	found := m.p.found[side]
	from := ""
	for _, id := range found {
		if from == "" || id == m.have[side].cur {
			from = markName(m.x.s.st.pair, id)
		}
	}
	made := from == ""
	if !made {
		if err := t.move(from, to); err != nil {
			if _, gone := t.lstat(from); gone != nil {
				return gone // this is another folder by now
			}
			if m.p.marked[side] && mayNotWrite(err) {
				// It stays the right one. Where names can never be changed,
				// a new one each time would be too many.
				return err
			}
			made = true // somebody has the old one open
		}
	}
	if made {
		if err := createMark(t, to); err != nil {
			return err
		}
	}
	for _, id := range found {
		if name := markName(m.x.s.st.pair, id); made || name != from {
			t.remove(name)
		}
	}
	m.x.dirty(side, "")
	m.x.batch.marks[side] = &mark{cur: m.id}
	return nil
}

func createMark(t tree, name string) error {
	f, err := t.create(name, 0o644, false)
	if err != nil {
		return err
	}
	if _, err = io.WriteString(f, markText); err == nil {
		err = t.flush([]io.Closer{f})[0]
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.remove(name)
	}
	return err
}

// passed counts the time that goes by from sync to sync, for the age of old
// versions. This computer's clock may be wrong at any of them. All times are
// in nanoseconds.
type passed struct {
	total int64
	last  int64 // the latest time that a sync saw
	// back is the time of the last sync if the clock was behind last then,
	// else 0, and counted what was added to total since.
	back, counted int64
}

// tick adds the time since the last sync, but not more than most: after a
// longer pause, nobody can say whether the time went by or the clock was put
// right.
func (c *passed) tick(now, most int64) {
	since := func(t int64) int64 {
		if d := now - t; d >= 0 {
			return d
		}
		return most // too large for an int64
	}
	switch {
	case *c == passed{}:
		c.last = now
	case now >= c.last:
		// While the clock was behind, a part of this time was counted.
		c.total += min(max(since(c.last)-c.counted, 0), most)
		c.last, c.back, c.counted = now, 0, 0
	case c.back != 0 && now >= c.back:
		d := min(since(c.back), most)
		c.total += d
		c.back, c.counted = now, c.counted+d
	default:
		c.back = now
	}
}

// worthSaving reports whether the state should have c, which came of old by a
// tick. Not after each sync: some run every minute, and most have nothing to
// write.
func (c passed) worthSaving(old passed, keep time.Duration) bool {
	behind := c.back != 0 && (old.back == 0 || c.back < old.back)
	return behind || c.total-old.total >= int64(keep/100)
}
