package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"

	"github.com/pion/rtcp"
)

// rtcpVectors prints Pion-marshalled RTCP packets (hex) as JSON.
func rtcpVectors(args []string) error {
	pkts := map[string]rtcp.Packet{
		"sr": &rtcp.SenderReport{SSRC: 0x902f9e2e, NTPTime: 0xda8bd1fcdddda05a, RTPTime: 0xaaf4edd5, PacketCount: 1, OctetCount: 2,
			Reports: []rtcp.ReceptionReport{{SSRC: 0xbc5e9a40, FractionLost: 10, TotalLost: 300, LastSequenceNumber: 0x46e1, Jitter: 273, LastSenderReport: 0x9f36432, Delay: 150137}}},
		"rr":   &rtcp.ReceiverReport{SSRC: 0x902f9e2e, Reports: []rtcp.ReceptionReport{{SSRC: 0xbc5e9a40, FractionLost: 0, TotalLost: 0, LastSequenceNumber: 0x46e1, Jitter: 273, LastSenderReport: 0x9f36432, Delay: 150137}}},
		"sdes": &rtcp.SourceDescription{Chunks: []rtcp.SourceDescriptionChunk{{Source: 0x10000000, Items: []rtcp.SourceDescriptionItem{{Type: rtcp.SDESCNAME, Text: "{9c00eb92-1afb-9d49-a47d-91f64eee69f5}"}}}}},
		"bye":  &rtcp.Goodbye{Sources: []uint32{0x01020304, 0x05060708}, Reason: "FOO"},
		"nack": &rtcp.TransportLayerNack{SenderSSRC: 0x902f9e2e, MediaSSRC: 0x902f9e2e, Nacks: []rtcp.NackPair{{PacketID: 0xaaa, LostPackets: 0x5555}, {PacketID: 0x1000, LostPackets: 0}}},
		"pli":  &rtcp.PictureLossIndication{SenderSSRC: 0x902f9e2e, MediaSSRC: 0x902f9e2e},
		"fir":  &rtcp.FullIntraRequest{SenderSSRC: 0x0, MediaSSRC: 0x4bc4fcb4, FIR: []rtcp.FIREntry{{SSRC: 0x12345678, SequenceNumber: 0x42}}},
		"remb": &rtcp.ReceiverEstimatedMaximumBitrate{SenderSSRC: 1, Bitrate: 8927168, SSRCs: []uint32{1215622422}},
		"twcc": &rtcp.TransportLayerCC{SenderSSRC: 4195875351, MediaSSRC: 1124282272, BaseSequenceNumber: 153, PacketStatusCount: 1, ReferenceTime: 4057090, FbPktCount: 23,
			PacketChunks: []rtcp.PacketStatusChunk{&rtcp.RunLengthChunk{PacketStatusSymbol: rtcp.TypeTCCPacketReceivedSmallDelta, RunLength: 1}},
			RecvDeltas:   []*rtcp.RecvDelta{{Type: rtcp.TypeTCCPacketReceivedSmallDelta, Delta: 37000}}},
	}
	out := map[string]string{}
	for k, p := range pkts {
		b, err := p.Marshal()
		if err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
		out[k] = hex.EncodeToString(b)
	}
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", " ")
	return e.Encode(out)
}

// twccDecode parses hex TWCC packets given as arguments with Pion and
// prints each packet's statuses and deltas (µs) as JSON.
func twccDecode(args []string) error {
	type pk struct {
		Base    uint16  `json:"base"`
		Count   uint16  `json:"count"`
		Ref     uint32  `json:"ref"`
		Symbols []int   `json:"symbols"`
		Deltas  []int64 `json:"deltas"`
	}
	var out []pk
	for _, a := range args {
		b, err := hex.DecodeString(a)
		if err != nil {
			return err
		}
		ps, err := rtcp.Unmarshal(b)
		if err != nil {
			return err
		}
		t, ok := ps[0].(*rtcp.TransportLayerCC)
		if !ok {
			return fmt.Errorf("not TWCC: %T", ps[0])
		}
		p := pk{Base: t.BaseSequenceNumber, Count: t.PacketStatusCount, Ref: t.ReferenceTime}
		for _, c := range t.PacketChunks {
			switch c := c.(type) {
			case *rtcp.RunLengthChunk:
				for i := 0; i < int(c.RunLength); i++ {
					p.Symbols = append(p.Symbols, int(c.PacketStatusSymbol))
				}
			case *rtcp.StatusVectorChunk:
				for _, s := range c.SymbolList {
					p.Symbols = append(p.Symbols, int(s))
				}
			}
		}
		p.Symbols = p.Symbols[:t.PacketStatusCount]
		for _, d := range t.RecvDeltas {
			p.Deltas = append(p.Deltas, d.Delta)
		}
		out = append(out, p)
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}
