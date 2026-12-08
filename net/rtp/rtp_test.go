package rtp

import (
	"bytes"
	"math/rand"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	cases := []Packet{
		{Header: Header{PayloadType: 111, SequenceNumber: 1, Timestamp: 2, SSRC: 3}, Payload: []byte("opus")},
		{Header: Header{Marker: true, PayloadType: 96, SequenceNumber: 65535, Timestamp: 1 << 31, SSRC: 0xdeadbeef,
			CSRC: []uint32{1, 2}, Extensions: []Extension{{1, []byte{0xaa}}, {3, []byte{1, 2, 3, 4, 5}}}}, Payload: []byte("vp8")},
		{Header: Header{PayloadType: 96, Extensions: []Extension{{20, []byte{1}}, {2, nil}}}, Payload: []byte("two-byte")},
		{Header: Header{PayloadType: 0, Padding: true}, Payload: []byte("pad"), PaddingSize: 7},
		{Header: Header{PayloadType: 0, ExtensionProfile: 0x1234, ExtensionData: []byte{1, 2, 3, 4}}, Payload: []byte("x")},
	}
	for i, p := range cases {
		b := p.Marshal()
		if len(b) != p.MarshalSize() {
			t.Fatalf("%d: size %d vs %d", i, len(b), p.MarshalSize())
		}
		var q Packet
		if err := q.Unmarshal(b); err != nil {
			t.Fatalf("%d: %v", i, err)
		}
		if !bytes.Equal(q.Marshal(), b) {
			t.Fatalf("%d: re-marshal differs", i)
		}
		if !bytes.Equal(q.Payload, p.Payload) || q.SequenceNumber != p.SequenceNumber || q.Marker != p.Marker {
			t.Fatalf("%d: %v vs %v", i, q.String(), p.String())
		}
		for _, e := range p.Extensions {
			got, ok := q.GetExtension(e.ID)
			if !ok || !bytes.Equal(got, e.Payload) {
				t.Fatalf("%d: ext %d", i, e.ID)
			}
		}
	}
}

// A packet captured from Chrome: one-byte extensions (abs-send-time,
// transport-cc, mid) and a VP8 payload descriptor.
func TestChromePacket(t *testing.T) {
	b := []byte{0x90, 0xe0, 0x1b, 0x9e, 0x5d, 0x2a, 0x13, 0x46, 0x1c, 0x5b, 0x3e, 0x8c,
		0xbe, 0xde, 0x00, 0x02, 0x22, 0x5e, 0x7b, 0x35, 0x31, 0x00, 0x05, 0x00,
		0x90, 0x80, 0xa1, 0xb2, 0x01, 0x02}
	var p Packet
	if err := p.Unmarshal(b); err != nil {
		t.Fatal(err)
	}
	if !p.Marker || p.PayloadType != 96 || p.SequenceNumber != 7070 || len(p.Extensions) != 2 {
		t.Fatalf("%v %+v", p.String(), p.Extensions)
	}
	if ts, _ := p.GetExtension(2); !bytes.Equal(ts, []byte{0x5e, 0x7b, 0x35}) {
		t.Fatal("abs-send-time")
	}
	if cc, _ := p.GetExtension(3); !bytes.Equal(cc, []byte{0x00, 0x05}) {
		t.Fatal("transport-cc")
	}
}

func TestUnwrapper(t *testing.T) {
	var u Unwrapper
	seqs := []uint16{65534, 65535, 0, 1, 65535, 2}
	want := []int64{65534, 65535, 65536, 65537, 65535, 65538}
	for i, s := range seqs {
		if got := u.Unwrap(s); got != want[i] {
			t.Fatalf("%d: %d want %d", i, got, want[i])
		}
	}
	if !SeqLess(65535, 0) || SeqLess(0, 65535) || SeqDiff(65535, 1) != 2 {
		t.Fatal("seq math")
	}
}

func TestH264RoundTrip(t *testing.T) {
	sps := []byte{0x67, 0x42, 0xc0, 0x1f, 0xda}
	pps := []byte{0x68, 0xce, 0x3c, 0x80}
	idr := append([]byte{0x65}, bytes.Repeat([]byte{0x11, 0x22, 0x33}, 1000)...)
	frame := append(append(append(append(append([]byte{0, 0, 0, 1}, sps...), 0, 0, 1), pps...), 0, 0, 0, 1), idr...)
	var pay H264Payloader
	payloads := pay.Payload(1200, frame)
	if len(payloads) < 3 || payloads[0][0]&0x1f != 24 {
		t.Fatalf("expected STAP-A then FU-A, got %d payloads type %d", len(payloads), payloads[0][0]&0x1f)
	}
	var d H264Depacketizer
	var out []byte
	for _, p := range payloads {
		b, err := d.Depacketize(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, b...)
	}
	nals := SplitAnnexB(out)
	if len(nals) != 3 || !bytes.Equal(nals[0], sps) || !bytes.Equal(nals[1], pps) || !bytes.Equal(nals[2], idr) {
		t.Fatalf("got %d nals", len(nals))
	}
}

func TestVP8(t *testing.T) {
	var pay VP8Payloader
	frame := bytes.Repeat([]byte{0x10, 0x02, 0x00}, 900) // key frame tag (bit 0 = 0)
	z := &Packetizer{MTU: 1200, PayloadType: 96, SSRC: 1, Payloader: &pay, ClockRate: 90000}
	pkts := z.Packetize(frame, 3000)
	if len(pkts) != 3 || !pkts[2].Marker || pkts[0].Marker {
		t.Fatalf("%d packets", len(pkts))
	}
	sb := NewSampleBuilder(&VP8Depacketizer{}, 90000, time.Second)
	// Deliver out of order.
	sb.Push(pkts[2])
	sb.Push(pkts[0])
	if sb.Pop() != nil {
		t.Fatal("incomplete frame popped")
	}
	sb.Push(pkts[1])
	s := sb.Pop()
	if s == nil || !bytes.Equal(s.Data, frame) || s.Dropped != 0 {
		t.Fatalf("sample %v", s)
	}
}

func TestSampleBuilderLoss(t *testing.T) {
	z := &Packetizer{MTU: 200, PayloadType: 96, SSRC: 1, Payloader: &VP8Payloader{}, ClockRate: 90000, Sequence: 65000}
	sb := NewSampleBuilder(&VP8Depacketizer{}, 90000, 100*time.Millisecond)
	var got []*Sample
	r := rand.New(rand.NewSource(1))
	lostFrames := 0
	for f := 0; f < 200; f++ {
		frame := bytes.Repeat([]byte{byte(f)}, 50+r.Intn(700))
		pkts := z.Packetize(frame, 3000)
		drop := -1
		// No loss in the last frames: a gap is waited for until newer
		// packets are maxDelay ahead, so trailing gaps stay buffered.
		if f%10 == 5 && f < 190 {
			drop = r.Intn(len(pkts))
			lostFrames++
		}
		for i, p := range pkts {
			if i != drop {
				sb.Push(p)
			}
		}
		for s := sb.Pop(); s != nil; s = sb.Pop() {
			got = append(got, s)
		}
	}
	if len(got) < 200-lostFrames-3 || len(got) > 200-lostFrames {
		t.Fatalf("got %d samples, lost %d frames", len(got), lostFrames)
	}
	dropped := 0
	for _, s := range got {
		if s.Data[0] != s.Data[len(s.Data)-1] {
			t.Fatal("mixed frame")
		}
		dropped += s.Dropped
	}
	if dropped == 0 {
		t.Fatal("losses not reported")
	}
}

func TestJitterBuffer(t *testing.T) {
	jb := NewJitterBuffer(48000)
	start := time.Unix(1000, 0)
	z := &Packetizer{MTU: 1200, PayloadType: 111, SSRC: 1, Payloader: OpusPayloader{}, ClockRate: 48000, Sequence: 65530}
	r := rand.New(rand.NewSource(2))
	type arr struct {
		p *Packet
		t time.Time
	}
	var arrivals []arr
	for i := 0; i < 100; i++ {
		p := z.Packetize([]byte{byte(i)}, 960)[0]
		if i == 50 {
			continue // lost
		}
		jit := time.Duration(r.Intn(30)) * time.Millisecond
		arrivals = append(arrivals, arr{p, start.Add(time.Duration(i)*20*time.Millisecond + jit)})
	}
	// Deliver in arrival order and play out every 5 ms.
	var out []byte
	ai := 0
	for now := start; now.Before(start.Add(3 * time.Second)); now = now.Add(5 * time.Millisecond) {
		for ai < len(arrivals) && !arrivals[ai].t.After(now) {
			jb.Push(arrivals[ai].p, arrivals[ai].t)
			ai++
		}
		for p := jb.Pop(now); p != nil; p = jb.Pop(now) {
			out = append(out, p.Payload[0])
		}
	}
	if len(out) != 99 || jb.Lost != 1 {
		t.Fatalf("played %d, lost %d", len(out), jb.Lost)
	}
	for i := 1; i < len(out); i++ {
		if out[i] <= out[i-1] {
			t.Fatalf("out of order at %d: %v", i, out[i-1:i+1])
		}
	}
	if jb.Delay() < 20*time.Millisecond {
		t.Fatal("delay did not adapt")
	}
}

func TestRTX(t *testing.T) {
	p := &Packet{Header: Header{PayloadType: 96, SequenceNumber: 77, SSRC: 1, Timestamp: 9}, Payload: []byte("data")}
	r := RTXEncode(p, 2, 97, 5)
	q, err := RTXDecode(r, 1, 96)
	if err != nil || q.SequenceNumber != 77 || string(q.Payload) != "data" || q.SSRC != 1 {
		t.Fatal(q, err)
	}
}

func FuzzUnmarshal(f *testing.F) {
	f.Add([]byte{0x90, 0xe0, 0x1b, 0x9e, 0x5d, 0x2a, 0x13, 0x46, 0x1c, 0x5b, 0x3e, 0x8c, 0xbe, 0xde, 0x00, 0x01, 0x22, 0x5e, 0x7b, 0x35})
	f.Fuzz(func(t *testing.T, b []byte) {
		var p Packet
		if p.Unmarshal(b) != nil {
			return
		}
		out, err := p.AppendMarshal(nil)
		if err != nil {
			return
		}
		var q Packet
		if err := q.Unmarshal(out); err != nil {
			t.Fatalf("re-parse: %v", err)
		}
		if !bytes.Equal(q.Payload, p.Payload) {
			t.Fatal("payload changed")
		}
		var h H264Depacketizer
		h.Depacketize(p.Payload)
		var v VP8Depacketizer
		v.Depacketize(p.Payload)
	})
}
