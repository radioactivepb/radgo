package rtcp

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"
)

// testdata/pion-vectors.json holds packets marshalled by Pion rtcp
// (internal/interop/pion: pionpeer rtcp-vectors). Each must parse and
// re-marshal to the same bytes.
func TestPionVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/pion-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vs map[string]string
	json.Unmarshal(data, &vs)
	want := map[string]Packet{
		"sr": &SenderReport{SSRC: 0x902f9e2e, NTPTime: 0xda8bd1fcdddda05a, RTPTime: 0xaaf4edd5, PacketCount: 1, OctetCount: 2,
			Reports: []ReceptionReport{{SSRC: 0xbc5e9a40, FractionLost: 10, TotalLost: 300, LastSequence: 0x46e1, Jitter: 273, LastSenderReport: 0x9f36432, Delay: 150137}}},
		"rr":   &ReceiverReport{SSRC: 0x902f9e2e, Reports: []ReceptionReport{{SSRC: 0xbc5e9a40, LastSequence: 0x46e1, Jitter: 273, LastSenderReport: 0x9f36432, Delay: 150137}}},
		"sdes": NewCNAME(0x10000000, "{9c00eb92-1afb-9d49-a47d-91f64eee69f5}"),
		"bye":  &Goodbye{Sources: []uint32{0x01020304, 0x05060708}, Reason: "FOO"},
		"nack": &TransportLayerNACK{SenderSSRC: 0x902f9e2e, MediaSSRC: 0x902f9e2e, Nacks: []NACKPair{{0xaaa, 0x5555}, {0x1000, 0}}},
		"pli":  &PictureLossIndication{SenderSSRC: 0x902f9e2e, MediaSSRC: 0x902f9e2e},
		"fir":  &FullIntraRequest{MediaSSRC: 0x4bc4fcb4, FIR: []FIREntry{{0x12345678, 0x42}}},
		"remb": &REMB{SenderSSRC: 1, Bitrate: 8927168, SSRCs: []uint32{1215622422}},
	}
	for name, hx := range vs {
		b, _ := hex.DecodeString(hx)
		pkts, err := Unmarshal(b)
		if err != nil || len(pkts) != 1 {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(pkts[0], want[name]) {
			// REMB mantissa rounding can lose low bits.
			if r, ok := pkts[0].(*REMB); !ok || r.Bitrate>>6 != want[name].(*REMB).Bitrate>>6 {
				t.Fatalf("%s: got %+v want %+v", name, pkts[0], want[name])
			}
		}
		out, err := want[name].Marshal()
		if err != nil || !bytes.Equal(out, b) {
			t.Fatalf("%s: marshal\n got %x\nwant %x", name, out, b)
		}
	}
}

func TestCompound(t *testing.T) {
	b, err := Marshal(&ReceiverReport{SSRC: 1}, NewCNAME(1, "x"), &PictureLossIndication{1, 2}, NewNACK(1, 2, []uint16{10, 11, 15, 27, 40}))
	if err != nil {
		t.Fatal(err)
	}
	pkts, err := Unmarshal(b)
	if err != nil || len(pkts) != 4 {
		t.Fatal(err, len(pkts))
	}
	n := pkts[3].(*TransportLayerNACK)
	if got := n.Sequences(); !reflect.DeepEqual(got, []uint16{10, 11, 15, 27, 40}) {
		t.Fatal(got)
	}
	if c, _ := pkts[1].(*SourceDescription).CNAME(1); c != "x" {
		t.Fatal("cname")
	}
}

func twccFixture() *TransportCC {
	fb := &TransportCC{SenderSSRC: 1, MediaSSRC: 2, ReferenceTime: 12345, FeedbackCount: 7}
	arr := time.Duration(0)
	for i := 0; i < 60; i++ {
		p := TWCCPacket{Sequence: uint16(65500 + i)}
		switch {
		case i%13 == 3: // lost
		case i == 20:
			arr += 100 * time.Millisecond // large delta
			p.Received, p.Arrival = true, arr
		case i == 21:
			arr -= 2 * time.Millisecond // reordered: negative
			p.Received, p.Arrival = true, arr
		default:
			arr += time.Duration(i%5) * time.Millisecond
			p.Received, p.Arrival = true, arr
		}
		fb.Packets = append(fb.Packets, p)
	}
	// A long run of losses for the run-length chunk.
	for i := 60; i < 80; i++ {
		fb.Packets = append(fb.Packets, TWCCPacket{Sequence: uint16(65500 + i)})
	}
	fb.Packets = append(fb.Packets, TWCCPacket{Sequence: uint16(44), Received: true, Arrival: arr + time.Millisecond})
	return fb
}

func TestTWCCRoundTrip(t *testing.T) {
	fb := twccFixture()
	b, err := fb.Marshal()
	if err != nil || len(b)%4 != 0 {
		t.Fatal(err, len(b))
	}
	pkts, err := Unmarshal(b)
	if err != nil {
		t.Fatal(err)
	}
	got := pkts[0].(*TransportCC)
	if got.ReferenceTime != fb.ReferenceTime || got.FeedbackCount != 7 || len(got.Packets) != len(fb.Packets) {
		t.Fatalf("%+v", got)
	}
	for i := range fb.Packets {
		if got.Packets[i] != fb.Packets[i] {
			t.Fatalf("packet %d: %+v want %+v", i, got.Packets[i], fb.Packets[i])
		}
	}
}

// Our TWCC encoding must decode identically in Pion.
func TestTWCCPion(t *testing.T) {
	bin := os.Getenv("RADLIB_PION")
	if bin == "" {
		t.Skip("RADLIB_PION not set")
	}
	fb := twccFixture()
	b, _ := fb.Marshal()
	out, err := exec.Command(bin, "twcc-decode", hex.EncodeToString(b)).Output()
	if err != nil {
		t.Fatal(err)
	}
	var res []struct {
		Base    uint16  `json:"base"`
		Count   uint16  `json:"count"`
		Symbols []int   `json:"symbols"`
		Deltas  []int64 `json:"deltas"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	r := res[0]
	if r.Base != 65500 || int(r.Count) != len(fb.Packets) || len(r.Symbols) != len(fb.Packets) {
		t.Fatalf("%+v", r)
	}
	prev := time.Duration(0)
	di := 0
	for i, p := range fb.Packets {
		if (r.Symbols[i] != 0) != p.Received {
			t.Fatalf("symbol %d", i)
		}
		if p.Received {
			want := (p.Arrival - prev).Microseconds()
			if r.Deltas[di] != want {
				t.Fatalf("delta %d: pion %d want %d", i, r.Deltas[di], want)
			}
			prev = p.Arrival
			di++
		}
	}
}

func TestTWCCRecorder(t *testing.T) {
	r := NewTWCCRecorder(1, 2)
	base := time.Unix(1700000000, 0)
	for i := 0; i < 100; i++ {
		if i == 50 {
			continue
		}
		r.Record(uint16(65490+i), base.Add(time.Duration(i)*time.Millisecond))
	}
	fbs := r.Feedback()
	if len(fbs) != 1 || len(fbs[0].Packets) != 100 || fbs[0].Packets[50].Received {
		t.Fatalf("%d feedback", len(fbs))
	}
	if r.Feedback() != nil {
		t.Fatal("repeated feedback")
	}
}

func TestReceiverStats(t *testing.T) {
	s := NewReceiverStats(9, 90000)
	now := time.Unix(1000, 0)
	for i := 0; i < 100; i++ {
		if i%10 == 0 && i > 0 {
			continue // 9 lost
		}
		seq := uint16(65500 + i)
		s.Received(seq, uint32(i*3000), now.Add(time.Duration(i)*33*time.Millisecond))
	}
	r, ok := s.Report(now.Add(4 * time.Second))
	if !ok || r.TotalLost != 9 || r.LastSequence != 65536+63 || r.FractionLost != 9*256/100 {
		t.Fatalf("%+v", r)
	}
	r2, _ := s.Report(now.Add(5 * time.Second))
	if r2.FractionLost != 0 {
		t.Fatal("interval not reset")
	}
}

func TestNACKGenerator(t *testing.T) {
	var g NACKGenerator
	g.RetryInterval = 10 * time.Millisecond
	g.MaxRetries = 2
	for _, s := range []uint16{65533, 65534, 1, 2} {
		g.Received(s)
	}
	now := time.Unix(10, 0)
	if m := g.Missing(now); !reflect.DeepEqual(m, []uint16{65535, 0}) {
		t.Fatal(m)
	}
	if m := g.Missing(now.Add(time.Millisecond)); len(m) != 0 {
		t.Fatal("retried too soon", m)
	}
	g.Received(0)
	if m := g.Missing(now.Add(20 * time.Millisecond)); !reflect.DeepEqual(m, []uint16{65535}) {
		t.Fatal(m)
	}
	if m := g.Missing(now.Add(40 * time.Millisecond)); len(m) != 0 {
		t.Fatal("exceeded retries", m)
	}
}

func TestRetransmitBuffer(t *testing.T) {
	b := NewRetransmitBuffer(300)
	for i := 0; i < 1000; i++ {
		b.Add(uint16(i), []byte{byte(i)})
	}
	if p, ok := b.Get(999); !ok || p[0] != 999%256 {
		t.Fatal("recent missing")
	}
	if _, ok := b.Get(100); ok {
		t.Fatal("old packet kept")
	}
}

// The estimator backs off when queueing delay grows and recovers after.
func TestBandwidthEstimator(t *testing.T) {
	e := NewBandwidthEstimator(1_000_000, 100_000, 5_000_000)
	start := time.Unix(1700000000, 0)
	seq := uint16(0)
	capacity := 600_000.0 // bits per second
	queue := time.Duration(0)
	now := start
	var pend []TWCCPacket
	ref := start
	for step := 0; step < 3000; step++ { // 10 ms steps, 30 s
		rate := float64(e.TargetBitrate())
		size := int(rate / 8 / 100 / 2) // two packets per step
		for k := 0; k < 2; k++ {
			e.OnSent(seq, size, now)
			// Bottleneck queue: drains at capacity.
			queue += time.Duration(float64(size*8) / capacity * float64(time.Second))
			arr := now.Add(20*time.Millisecond + queue)
			pend = append(pend, TWCCPacket{Sequence: seq, Received: true, Arrival: arr.Sub(ref)})
			seq++
		}
		queue -= 10 * time.Millisecond
		if queue < 0 {
			queue = 0
		}
		now = now.Add(10 * time.Millisecond)
		if step%10 == 9 {
			fb := &TransportCC{ReferenceTime: int32(ref.UnixNano() / int64(refUnit) & 0xffffff), Packets: pend}
			// Make arrivals relative to the 64 ms reference grid.
			grid := time.Unix(0, int64(fb.ReferenceTime)*int64(refUnit))
			for i := range fb.Packets {
				fb.Packets[i].Arrival += ref.Sub(grid)
			}
			e.OnFeedback(fb, now)
			pend = nil
		}
	}
	got := e.TargetBitrate()
	t.Logf("target %d bps over a %.0f bps bottleneck, queue %v", got, capacity, queue)
	if got > int(capacity*1.3) || got < int(capacity*0.4) || queue > 300*time.Millisecond {
		t.Fatalf("target %d with capacity %.0f", got, capacity)
	}
}

func FuzzUnmarshal(f *testing.F) {
	b, _ := twccFixture().Marshal()
	f.Add(b)
	c, _ := Marshal(&ReceiverReport{SSRC: 1}, NewCNAME(1, "x"))
	f.Add(c)
	f.Fuzz(func(t *testing.T, b []byte) {
		pkts, err := Unmarshal(b)
		if err != nil {
			return
		}
		for _, p := range pkts {
			p.Marshal()
			p.DestinationSSRC()
		}
	})
}
