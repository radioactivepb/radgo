// Package hwpic has what the decoders of graphics cards (vkvideo, vaapi) know
// about pictures and don't get from the card: what a frame looks like once it is
// decoded, and when it is shown.
package hwpic

import "git.radon.win/radon/radgo/radlib/media"

// Event says that a frame is to be shown now, that nothing will ask for it any
// more, or both.
type Event struct {
	Frame uint64
	Show  bool
	Last  bool
	// At is the packet with the time to show it at; nil means the one it
	// was decoded from.
	At *media.Packet
}

// MaxSlots is more than the slots of any codec's picture buffer.
const MaxSlots = 17

// SlotFrames knows which frame is in which slot. H.265, VP9 and AV1 show
// pictures by their slots.
type SlotFrames struct {
	next uint64
	In   [MaxSlots + 1]uint64 // the frame in each slot, 0 for none
}

// Put says that a new frame goes into a slot. The one that was there can't be
// shown any more.
func (s *SlotFrames) Put(slot int) (frame uint64, gone []Event) {
	gone = s.free(nil, slot)
	s.next++
	s.In[slot] = s.next
	return s.next, gone
}

func (s *SlotFrames) free(e []Event, slot int) []Event {
	if old := s.In[slot]; old != 0 {
		e = append(e, Event{Frame: old, Last: true})
		s.In[slot] = 0
	}
	return e
}

// Clear forgets all frames.
func (s *SlotFrames) Clear() { clear(s.In[:]) }

// After returns the events after a picture of VP9 or AV1: whether the one in a
// slot is shown, with the time of p, and which slots are free then.
func (s *SlotFrames) After(slot int, show bool, free []int, p media.Packet) (e []Event) {
	if show {
		p.Data = nil
		e = append(e, Event{Frame: s.In[slot], Show: true, At: &p})
	}
	for _, f := range free {
		e = s.free(e, f)
	}
	return e
}
