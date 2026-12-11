package rtp

import (
	"testing"
	"time"
)

// TestJitterBufferDelayZeroMeansDefault is issue #105: a zero or negative
// MinDelay or MaxDelay means the default (20 ms, 400 ms), not a literal
// bound of zero or less.
func TestJitterBufferDelayZeroMeansDefault(t *testing.T) {
	for _, jitter := range []float64{0, 0.001, 0.05, 1} { // seconds
		want := NewJitterBuffer(48000)
		want.jitter = jitter
		for _, v := range []time.Duration{0, -1, -time.Second, -1 << 63} {
			for _, field := range []string{"MinDelay", "MaxDelay", "both"} {
				jb := NewJitterBuffer(48000)
				jb.jitter = jitter
				if field != "MaxDelay" {
					jb.MinDelay = v
				}
				if field != "MinDelay" {
					jb.MaxDelay = v
				}
				if got := jb.Delay(); got != want.Delay() {
					t.Errorf("jitter %v, %s %v: Delay %v, want %v", jitter, field, v, got, want.Delay())
				}
			}
		}
	}
	jb := NewJitterBuffer(48000)
	jb.jitter = 1
	if got := jb.Delay(); got != 400*time.Millisecond {
		t.Errorf("default MaxDelay: Delay %v, want 400ms", got)
	}
	jb.jitter = 0
	if got := jb.Delay(); got != 20*time.Millisecond {
		t.Errorf("default MinDelay: Delay %v, want 20ms", got)
	}
	// Positive values still apply as given.
	jb.MinDelay, jb.MaxDelay = time.Millisecond, 50*time.Millisecond
	if got := jb.Delay(); got != 10*time.Millisecond {
		t.Errorf("MinDelay 1ms: Delay %v, want 10ms", got)
	}
	jb.jitter = 1
	if got := jb.Delay(); got != 50*time.Millisecond {
		t.Errorf("MaxDelay 50ms: Delay %v, want 50ms", got)
	}
}

// TestJitterBufferZeroMaxDelayPlays checks the playout effect of #105: with
// MaxDelay 0 a packet arriving 25 ms late must still be waited for.
func TestJitterBufferZeroMaxDelayPlays(t *testing.T) {
	for _, maxDelay := range []time.Duration{0, -time.Millisecond} {
		jb := NewJitterBuffer(8000)
		jb.MaxDelay = maxDelay
		start := time.Unix(1000, 0)
		p0 := &Packet{Header: Header{SequenceNumber: 1, Timestamp: 0}, Payload: []byte{0}}
		p1 := &Packet{Header: Header{SequenceNumber: 2, Timestamp: 160}, Payload: []byte{1}}
		p2 := &Packet{Header: Header{SequenceNumber: 3, Timestamp: 320}, Payload: []byte{2}}
		jb.Push(p0, start)
		jb.Push(p2, start.Add(40*time.Millisecond))
		// p1 is due at 20 ms + the target delay (at least 20 ms by
		// default) and arrives at 45 ms; a zero target delay would skip it.
		var got []byte
		for p := jb.Pop(start.Add(41 * time.Millisecond)); p != nil; p = jb.Pop(start.Add(41 * time.Millisecond)) {
			got = append(got, p.Payload[0])
		}
		jb.Push(p1, start.Add(45*time.Millisecond))
		for now := start.Add(45 * time.Millisecond); now.Before(start.Add(time.Second)); now = now.Add(5 * time.Millisecond) {
			for p := jb.Pop(now); p != nil; p = jb.Pop(now) {
				got = append(got, p.Payload[0])
			}
		}
		if string(got) != "\x00\x01\x02" || jb.Lost != 0 {
			t.Errorf("MaxDelay %v: played %v, lost %d; want [0 1 2], 0", maxDelay, got, jb.Lost)
		}
	}
}
