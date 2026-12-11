package quic

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestVarintTable covers every length boundary (RFC 9000 section 16) and the
// examples of RFC 9000 Appendix A.1.
func TestVarintTable(t *testing.T) {
	tests := []struct {
		v    uint64
		enc  string
		size int
	}{
		{0, "00", 1},
		{37, "25", 1},
		{63, "3f", 1},
		{64, "4040", 2},
		{15293, "7bbd", 2},
		{16383, "7fff", 2},
		{16384, "80004000", 4},
		{494878333, "9d7f3e7d", 4},
		{1073741823, "bfffffff", 4},
		{1073741824, "c000000040000000", 8},
		{151288809941952652, "c2197c5eff14e88c", 8},
		{MaxVarint, "ffffffffffffffff", 8},
	}
	for _, tt := range tests {
		if got := VarintLen(tt.v); got != tt.size {
			t.Errorf("VarintLen(%d) = %d, want %d", tt.v, got, tt.size)
		}
		enc := AppendVarint([]byte{0xee}, tt.v) // appends, never overwrites
		if enc[0] != 0xee || !reflect.DeepEqual(enc[1:], h(tt.enc)) {
			t.Errorf("AppendVarint(%d) = %x, want ee%s", tt.v, enc, tt.enc)
		}
		v, n, err := ReadVarint(append(h(tt.enc), 0xaa, 0xbb)) // trailing bytes are left alone
		if err != nil || v != tt.v || n != tt.size {
			t.Errorf("ReadVarint(%s) = %d, %d, %v; want %d, %d", tt.enc, v, n, err, tt.v, tt.size)
		}
	}
	// RFC 9000 A.1: a value may be sent in a longer form than needed.
	if v, n, err := ReadVarint(h("4025")); err != nil || v != 37 || n != 2 {
		t.Errorf("two-byte 37 = %d, %d, %v", v, n, err)
	}
	if got := appendVarint2(nil, 37); !reflect.DeepEqual(got, h("4025")) {
		t.Errorf("appendVarint2(37) = %x", got)
	}
	for _, in := range []string{"", "40", "80ffff", "c0000000000000"} {
		if _, _, err := ReadVarint(h(in)); !errors.Is(err, errShort) {
			t.Errorf("ReadVarint(%q) error = %v, want a truncation error", in, err)
		}
	}
}

func TestRangeSetTable(t *testing.T) {
	type op struct{ start, end uint64 }
	tests := []struct {
		name string
		adds []op
		want rangeSet
	}{
		{"empty range ignored", []op{{5, 5}, {7, 3}}, nil},
		{"disjoint sorted", []op{{1, 2}, {5, 6}}, rangeSet{{1, 2}, {5, 6}}},
		{"disjoint reversed", []op{{5, 6}, {1, 2}}, rangeSet{{1, 2}, {5, 6}}},
		{"adjacent merge", []op{{1, 3}, {3, 5}}, rangeSet{{1, 5}}},
		{"adjacent merge before", []op{{3, 5}, {1, 3}}, rangeSet{{1, 5}}},
		{"overlap merge", []op{{1, 4}, {3, 8}}, rangeSet{{1, 8}}},
		{"contained", []op{{1, 10}, {3, 4}}, rangeSet{{1, 10}}},
		{"bridges three", []op{{1, 2}, {4, 5}, {7, 8}, {2, 7}}, rangeSet{{1, 8}}},
		{"gap of one stays", []op{{1, 2}, {3, 4}}, rangeSet{{1, 2}, {3, 4}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r rangeSet
			for _, o := range tt.adds {
				r.add(o.start, o.end)
			}
			if len(r) == 0 && len(tt.want) == 0 {
				return
			}
			if !reflect.DeepEqual(r, tt.want) {
				t.Errorf("set = %v, want %v", r, tt.want)
			}
		})
	}

	set := rangeSet{{10, 20}, {30, 40}}
	queries := []struct {
		start, end uint64
		contains   bool
	}{
		{10, 20, true}, {12, 15, true}, {10, 21, false}, {9, 12, false},
		{15, 35, false}, {20, 30, false}, {30, 40, true}, {39, 40, true}, {40, 41, false},
	}
	for _, q := range queries {
		if got := set.contains(q.start, q.end); got != q.contains {
			t.Errorf("contains(%d, %d) = %v, want %v", q.start, q.end, got, q.contains)
		}
	}
	for v, want := range map[uint64]bool{9: false, 10: true, 19: true, 20: false, 29: false, 30: true, 40: false} {
		if got := set.has(v); got != want {
			t.Errorf("has(%d) = %v, want %v", v, got, want)
		}
	}
	for base, want := range map[uint64]uint64{0: 0, 10: 20, 15: 20, 20: 20, 25: 25, 30: 40} {
		if got := set.prefix(base); got != want {
			t.Errorf("prefix(%d) = %d, want %d", base, got, want)
		}
	}
	for _, tt := range []struct {
		start, end uint64
		want       []span
	}{
		{0, 5, []span{{0, 5}}},
		{10, 20, nil},
		{5, 15, []span{{5, 10}}},
		{15, 35, []span{{20, 30}}},
		{0, 50, []span{{0, 10}, {20, 30}, {40, 50}}},
		{40, 50, []span{{40, 50}}},
		{12, 12, nil},
	} {
		if got := set.subtract(tt.start, tt.end); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("subtract(%d, %d) = %v, want %v", tt.start, tt.end, got, tt.want)
		}
	}
	for _, tt := range []struct {
		below uint64
		want  rangeSet
	}{
		{0, rangeSet{{10, 20}, {30, 40}}},
		{10, rangeSet{{10, 20}, {30, 40}}},
		{15, rangeSet{{15, 20}, {30, 40}}},
		{20, rangeSet{{30, 40}}},
		{35, rangeSet{{35, 40}}},
		{40, rangeSet{}},
		{99, rangeSet{}},
	} {
		s := append(rangeSet(nil), set...)
		s.removeBelow(tt.below)
		if len(s) != len(tt.want) || (len(s) > 0 && !reflect.DeepEqual(s, tt.want)) {
			t.Errorf("removeBelow(%d) = %v, want %v", tt.below, s, tt.want)
		}
	}
}

// TestParseParamsTable checks the transport parameter rules of RFC 9000
// section 18.2 (defaults, limits, duplicates, encoding of each value).
func TestParseParamsTable(t *testing.T) {
	enc := func(parts ...[]byte) []byte {
		var b []byte
		for _, p := range parts {
			b = append(b, p...)
		}
		return b
	}
	num := func(id, v uint64) []byte { return appendParam(nil, id, v) }
	raw := func(id uint64, v []byte) []byte { return appendParamBytes(nil, id, v) }

	t.Run("defaults", func(t *testing.T) {
		p, err := parseParams(nil)
		if err != nil {
			t.Fatal(err)
		}
		if p.maxUDPPayload != 65527 || p.ackDelayExponent != 3 || p.maxAckDelay != 25*time.Millisecond || p.activeCIDLimit != 2 {
			t.Errorf("defaults = %+v", p)
		}
	})
	t.Run("all values", func(t *testing.T) {
		reset := make([]byte, 16)
		reset[0] = 9
		p, err := parseParams(enc(
			raw(tpOriginalDCID, []byte{1, 2}),
			num(tpMaxIdleTimeout, 30000),
			raw(tpStatelessReset, reset),
			num(tpMaxUDPPayload, 1500),
			num(tpInitialMaxData, 100),
			num(tpMaxStreamDataBidiL, 101),
			num(tpMaxStreamDataBidiR, 102),
			num(tpMaxStreamDataUni, 103),
			num(tpMaxStreamsBidi, 104),
			num(tpMaxStreamsUni, 105),
			num(tpAckDelayExponent, 20),
			num(tpMaxAckDelay, 16383),
			raw(tpDisableMigration, nil),
			num(tpActiveCIDLimit, 8),
			raw(tpInitialSCID, []byte{7}),
			raw(tpRetrySCID, []byte{8, 9}),
			raw(0x2ab2, []byte("grease")), // unknown ids are ignored
		))
		if err != nil {
			t.Fatal(err)
		}
		want := transportParams{
			originalDCID: []byte{1, 2}, hasOriginalDCID: true, maxIdleTimeout: 30 * time.Second,
			statelessReset: reset, maxUDPPayload: 1500, initialMaxData: 100,
			maxStreamDataBidiL: 101, maxStreamDataBidiR: 102, maxStreamDataUni: 103,
			maxStreamsBidi: 104, maxStreamsUni: 105, ackDelayExponent: 20,
			maxAckDelay: 16383 * time.Millisecond, disableMigration: true, activeCIDLimit: 8,
			initialSCID: []byte{7}, hasInitialSCID: true, retrySCID: []byte{8, 9}, hasRetrySCID: true,
		}
		if !reflect.DeepEqual(*p, want) {
			t.Errorf("params = %+v\nwant     %+v", *p, want)
		}
	})
	t.Run("empty connection id is present", func(t *testing.T) {
		p, err := parseParams(raw(tpInitialSCID, nil))
		if err != nil || !p.hasInitialSCID || len(p.initialSCID) != 0 {
			t.Errorf("= %+v, %v", p, err)
		}
	})
	bad := []struct {
		name string
		in   []byte
	}{
		{"max_udp_payload_size below 1200", num(tpMaxUDPPayload, 1199)},
		{"ack_delay_exponent above 20", num(tpAckDelayExponent, 21)},
		{"max_ack_delay of 2^14", num(tpMaxAckDelay, 1<<14)},
		{"active_connection_id_limit below 2", num(tpActiveCIDLimit, 1)},
		{"bidi streams above 2^60", num(tpMaxStreamsBidi, 1<<60+1)},
		{"uni streams above 2^60", num(tpMaxStreamsUni, 1<<60+1)},
		{"duplicate parameter", enc(num(tpInitialMaxData, 1), num(tpInitialMaxData, 2))},
		{"stateless reset token of 15 bytes", raw(tpStatelessReset, make([]byte, 15))},
		{"stateless reset token of 17 bytes", raw(tpStatelessReset, make([]byte, 17))},
		{"value longer than its integer", raw(tpInitialMaxData, []byte{0x01, 0x00})},
		{"value shorter than its varint says", raw(tpInitialMaxData, []byte{0x40})},
		{"empty integer value", raw(tpInitialMaxData, nil)},
		{"length past the end", []byte{tpInitialMaxData, 0x04, 0x01}},
		{"truncated id", []byte{0x40}},
		{"id with no length", []byte{tpInitialMaxData}},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			if p, err := parseParams(tt.in); err == nil {
				t.Errorf("parseParams accepted %x: %+v", tt.in, p)
			}
		})
	}
	t.Run("limits are inclusive", func(t *testing.T) {
		for name, in := range map[string][]byte{
			"udp 1200":        num(tpMaxUDPPayload, 1200),
			"streams 2^60":    num(tpMaxStreamsBidi, 1<<60),
			"cid limit 2":     num(tpActiveCIDLimit, 2),
			"ack exponent 0":  num(tpAckDelayExponent, 0),
			"ack delay 16383": num(tpMaxAckDelay, 1<<14-1),
		} {
			if _, err := parseParams(in); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
	t.Run("parsed ids do not alias the input", func(t *testing.T) {
		in := raw(tpInitialSCID, []byte{1, 2, 3})
		p, _ := parseParams(in)
		in[len(in)-1] = 0xff
		if p.initialSCID[2] != 3 {
			t.Error("initialSCID shares memory with the input")
		}
	})
}

// TestRTTUpdate checks the estimator against RFC 9002 section 5.3 by hand
// calculation.
func TestRTTUpdate(t *testing.T) {
	ms := time.Millisecond
	var r rttState
	r.init()
	if r.smoothed != initialRTT || r.rttvar != initialRTT/2 {
		t.Fatalf("init = %v, %v", r.smoothed, r.rttvar)
	}
	if got, want := r.pto(), initialRTT+4*(initialRTT/2); got != want {
		t.Errorf("initial pto = %v, want %v", got, want)
	}
	// First sample: smoothed = latest, rttvar = latest/2, no ack delay used.
	r.update(100*ms, 30*ms)
	if r.smoothed != 100*ms || r.rttvar != 50*ms || r.min != 100*ms || r.latest != 100*ms {
		t.Fatalf("first sample: %+v", r)
	}
	// 140 ms with 20 ms ack delay: adjusted 120 (140 >= min 100 + 20);
	// rttvar = (3*50 + |100-120|)/4 = 42.5; smoothed = (7*100 + 120)/8 = 102.5.
	r.update(140*ms, 20*ms)
	if r.smoothed != 102500*time.Microsecond || r.rttvar != 42500*time.Microsecond {
		t.Errorf("second sample: smoothed %v rttvar %v", r.smoothed, r.rttvar)
	}
	// The ack delay is not subtracted when it would take the sample below min_rtt.
	s0, v0 := r.smoothed, r.rttvar
	r.update(110*ms, 20*ms) // 110 < 100 + 20, so adjusted = 110
	d := s0 - 110*ms
	if d < 0 {
		d = -d
	}
	if want := (3*v0 + d) / 4; r.rttvar != want {
		t.Errorf("rttvar = %v, want %v", r.rttvar, want)
	}
	if want := (7*s0 + 110*ms) / 8; r.smoothed != want {
		t.Errorf("smoothed = %v, want %v", r.smoothed, want)
	}
	// A new minimum is recorded.
	r.update(80*ms, 0)
	if r.min != 80*ms {
		t.Errorf("min = %v, want 80ms", r.min)
	}
	// PTO has a floor of one granularity for the variance term.
	z := rttState{smoothed: 10 * ms}
	if got := z.pto(); got != 10*ms+granularity {
		t.Errorf("pto with zero variance = %v, want %v", got, 10*ms+granularity)
	}
}

func TestErrorStrings(t *testing.T) {
	cause := errors.New("tls: handshake failure")
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"transport local", &TransportError{Code: ProtocolViolation}, "quic: local transport error 0xa"},
		{"transport peer reason", &TransportError{Code: FlowControlError, Reason: "too much", Remote: true}, "quic: peer transport error 0x3: too much"},
		{"transport crypto alert", &TransportError{Code: CryptoErrorBase + 40, Remote: true}, "quic: peer transport error CRYPTO_ERROR (TLS alert 40)"},
		{"transport crypto last alert", &TransportError{Code: CryptoErrorBase + 255}, "quic: local transport error CRYPTO_ERROR (TLS alert 255)"},
		{"transport above crypto range", &TransportError{Code: CryptoErrorBase + 256}, "quic: local transport error 0x200"},
		{"transport wrapped error wins", &TransportError{Code: CryptoErrorBase + 40, Reason: "x", Err: cause}, "tls: handshake failure"},
		{"application", &ApplicationError{Code: 0x100}, "quic: local application error 0x100"},
		{"application peer reason", &ApplicationError{Code: 0x10c, Reason: "bye", Remote: true}, "quic: peer application error 0x10c: bye"},
		{"stream reset by peer", &StreamError{StreamID: 4, Code: 0x10, Remote: true}, "quic: stream 4 reset by peer with error 0x10"},
		{"stream canceled", &StreamError{StreamID: 8, Code: 0x11}, "quic: stream 8 canceled with error 0x11"},
	}
	for _, tt := range tests {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
	te := &TransportError{Code: 1, Err: cause}
	if !errors.Is(te, cause) {
		t.Error("TransportError does not unwrap to its cause")
	}
	if (&TransportError{Code: 1}).Unwrap() != nil {
		t.Error("Unwrap of a plain error is not nil")
	}
	// RFC 9000 section 20.1 numbering.
	codes := map[string]struct{ got, want uint64 }{
		"NO_ERROR": {NoError, 0}, "INTERNAL_ERROR": {InternalError, 1}, "CONNECTION_REFUSED": {ConnectionRefused, 2},
		"FLOW_CONTROL_ERROR": {FlowControlError, 3}, "STREAM_LIMIT_ERROR": {StreamLimitError, 4},
		"STREAM_STATE_ERROR": {StreamStateError, 5}, "FINAL_SIZE_ERROR": {FinalSizeError, 6},
		"FRAME_ENCODING_ERROR": {FrameEncodingError, 7}, "TRANSPORT_PARAMETER_ERROR": {TransportParameterError, 8},
		"CONNECTION_ID_LIMIT_ERROR": {ConnectionIDLimitError, 9}, "PROTOCOL_VIOLATION": {ProtocolViolation, 10},
		"INVALID_TOKEN": {InvalidToken, 11}, "APPLICATION_ERROR": {ApplicationErrorCode, 12},
		"CRYPTO_BUFFER_EXCEEDED": {CryptoBufferExceeded, 13}, "KEY_UPDATE_ERROR": {KeyUpdateError, 14},
		"AEAD_LIMIT_REACHED": {AEADLimitReached, 15}, "NO_VIABLE_PATH": {NoViablePath, 16},
		"CRYPTO_ERROR base": {CryptoErrorBase, 0x100},
	}
	for name, c := range codes {
		if c.got != c.want {
			t.Errorf("%s = %#x, want %#x", name, c.got, c.want)
		}
	}
	for _, e := range []error{ErrIdleTimeout, ErrHandshakeTimeout, ErrVersionNegotiation, ErrStatelessReset} {
		if !strings.HasPrefix(e.Error(), "quic: ") {
			t.Errorf("%q lacks the package prefix", e)
		}
	}
}
