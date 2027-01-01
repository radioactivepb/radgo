package decode

import (
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
)

// lateFailure is a decoder whose second of three frames fails only when it is
// drained.
type lateFailure struct{ calls int }

func (*lateFailure) push([]byte, int64) ([]ownFrame, error) { return nil, nil }

func (l *lateFailure) drain() ([]ownFrame, error) {
	l.calls++
	switch l.calls {
	case 1:
		return []ownFrame{{&video.Frame{Width: 1}, 1}}, nil
	case 2:
		return nil, errors.New("damaged")
	case 3:
		return []ownFrame{{&video.Frame{Width: 3}, 3}}, nil
	}
	return nil, nil
}

func TestOwnDrainAfterFailure(t *testing.T) {
	make := func() pusher { return new(lateFailure) }
	s := &own{make: make, d: make(), track: media.Track{Timescale: 1000}}
	frames, err := s.drain()
	if len(frames) != 2 || frames[0].Width != 1 || frames[1].Width != 3 {
		t.Errorf("got %d frames, want the two around the damaged one", len(frames))
	}
	if !errors.Is(err, ErrData) {
		t.Errorf("error %v", err)
	}
}
