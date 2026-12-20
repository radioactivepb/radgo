package quic

import (
	"context"
	"errors"
	"io"
)

const (
	streamWindow  = 8 << 20
	connWindow    = 16 << 20
	maxSendBuffer = 1 << 20
)

// Stream is a QUIC stream. Read and Write may be used from different
// goroutines; each must not be called concurrently with itself.
type Stream struct {
	c    *Conn
	id   uint64
	recv bool // has a receive side
	send bool // has a send side

	// send side
	sendBuf      []byte // data from sendBase onwards
	sendBase     uint64
	sendNext     uint64 // next never-sent offset
	sendAcked    rangeSet
	sendLost     []span
	sendMax      uint64
	finQueued    bool
	finSent      bool
	finAcked     bool
	resetCode    *uint64
	resetPending bool
	resetAcked   bool
	writeErr     error
	wnotify      chan struct{}

	// receive side
	recvBuf     []byte
	ooo         []chunk
	recvOff     uint64 // end of contiguous data received
	readOff     uint64 // bytes handed to Read
	recvHighest uint64
	finalSize   int64
	recvMax     uint64
	msdPending  bool
	resetRecv   bool
	resetErr    error
	readCancel  bool
	stopCode    uint64
	stopPending bool
	rnotify     chan struct{}
	removed     bool
	accepted    bool // returned by AcceptUniStream
}

type chunk struct {
	off  uint64
	data []byte
}

// maxChunks bounds the number of separate out-of-order pieces buffered for
// one stream; a peer that leaves more holes than this is misbehaving.
const maxChunks = 4096

// insertChunk adds the parts of data (at offset off) that list does not
// already hold. list is sorted and its chunks never overlap, so the memory
// it uses is bounded by the flow control window no matter how often the
// peer repeats or overlaps data. Adjacent pieces are merged.
func insertChunk(list []chunk, off uint64, data []byte) []chunk {
	end := off + uint64(len(data))
	out := make([]chunk, 0, len(list)+1)
	put := func(o uint64, d []byte, own bool) {
		if n := len(out); n > 0 && out[n-1].off+uint64(len(out[n-1].data)) == o {
			out[n-1].data = append(out[n-1].data, d...)
			return
		}
		if !own {
			d = append([]byte(nil), d...)
		}
		out = append(out, chunk{o, d})
	}
	cur := off
	for _, x := range list {
		if cur < end && x.off > cur {
			pe := min(end, x.off)
			put(cur, data[cur-off:pe-off], false)
		}
		put(x.off, x.data, true)
		if xe := x.off + uint64(len(x.data)); xe > cur {
			cur = xe
		}
	}
	if cur < end {
		put(cur, data[cur-off:], false)
	}
	return out
}

func newStream(c *Conn, id uint64) *Stream {
	s := &Stream{c: c, id: id, finalSize: -1,
		rnotify: make(chan struct{}, 1), wnotify: make(chan struct{}, 1)}
	local := id&1 == 0
	uni := id&2 != 0
	s.send = !uni || local
	s.recv = !uni || !local
	if s.recv {
		s.recvMax = streamWindow
	}
	if s.send && c.peer != nil {
		switch {
		case uni:
			s.sendMax = c.peer.maxStreamDataUni
		case local:
			s.sendMax = c.peer.maxStreamDataBidiR
		default:
			s.sendMax = c.peer.maxStreamDataBidiL
		}
	}
	if !s.send {
		s.finAcked = true
	}
	return s
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// StreamID returns the stream's ID.
func (s *Stream) StreamID() uint64 { return s.id }

// Read reads stream data. It returns io.EOF after the peer's FIN.
func (s *Stream) Read(p []byte) (int, error) {
	return s.ReadContext(context.Background(), p)
}

// ReadContext is Read with a context that can abort the wait.
func (s *Stream) ReadContext(ctx context.Context, p []byte) (int, error) {
	if !s.recv {
		return 0, errors.New("quic: read on send-only stream")
	}
	c := s.c
	for {
		c.mu.Lock()
		if s.readCancel {
			c.mu.Unlock()
			return 0, &StreamError{StreamID: s.id, Code: s.stopCode}
		}
		if len(s.recvBuf) > 0 {
			n := copy(p, s.recvBuf)
			s.recvBuf = s.recvBuf[n:]
			if len(s.recvBuf) == 0 {
				s.recvBuf = nil
			}
			s.readOff += uint64(n)
			c.onConsumed(s, uint64(n))
			c.mu.Unlock()
			return n, nil
		}
		if s.resetRecv {
			err := s.resetErr
			c.mu.Unlock()
			return 0, err
		}
		if s.finalSize >= 0 && s.readOff == uint64(s.finalSize) {
			c.maybeRemove(s)
			c.mu.Unlock()
			return 0, io.EOF
		}
		if c.err != nil {
			err := c.err
			c.mu.Unlock()
			return 0, err
		}
		c.mu.Unlock()
		select {
		case <-s.rnotify:
		case <-c.closed:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

// Write queues data for sending, blocking while too much is unacknowledged.
func (s *Stream) Write(p []byte) (int, error) {
	return s.WriteContext(context.Background(), p)
}

// WriteContext is Write with a context that can abort the wait for
// send buffer room (while flow control or unacknowledged data hold the
// buffer full). It returns the number of bytes queued before ctx was done
// and ctx.Err(); those bytes stay queued and are still sent. A ctx that is
// already done does not stop a write that needs no wait, as with
// ReadContext. Cancelling the wait does not reset the stream; call
// CancelWrite for that.
func (s *Stream) WriteContext(ctx context.Context, p []byte) (int, error) {
	if !s.send {
		return 0, errors.New("quic: write on receive-only stream")
	}
	c := s.c
	n := 0
	for len(p) > 0 {
		c.mu.Lock()
		if s.writeErr != nil || c.err != nil {
			err := s.writeErr
			if err == nil {
				err = c.err
			}
			c.mu.Unlock()
			return n, err
		}
		if s.finQueued {
			c.mu.Unlock()
			return n, errors.New("quic: write on closed stream")
		}
		room := maxSendBuffer - len(s.sendBuf)
		if room <= 0 {
			c.mu.Unlock()
			select {
			case <-s.wnotify:
			case <-c.closed:
			case <-ctx.Done():
				return n, ctx.Err()
			}
			continue
		}
		m := min(room, len(p))
		s.sendBuf = append(s.sendBuf, p[:m]...)
		p = p[m:]
		n += m
		c.mu.Unlock()
		c.kick()
	}
	return n, nil
}

// Close ends the send side of the stream with a FIN.
func (s *Stream) Close() error {
	if !s.send {
		return nil
	}
	c := s.c
	c.mu.Lock()
	if s.resetCode == nil {
		s.finQueued = true
	}
	c.mu.Unlock()
	c.kick()
	return nil
}

// CancelWrite aborts the send side with RESET_STREAM.
func (s *Stream) CancelWrite(code uint64) {
	if !s.send {
		return
	}
	c := s.c
	c.mu.Lock()
	s.resetLocked(code, &StreamError{StreamID: s.id, Code: code})
	c.mu.Unlock()
	c.kick()
}

func (s *Stream) resetLocked(code uint64, err error) {
	if s.resetCode != nil || s.finAcked {
		return
	}
	s.resetCode = &code
	s.resetPending = true
	s.sendBuf, s.sendLost = nil, nil
	if s.writeErr == nil {
		s.writeErr = err
	}
	signal(s.wnotify)
}

// CancelRead aborts the receive side with STOP_SENDING.
func (s *Stream) CancelRead(code uint64) {
	if !s.recv {
		return
	}
	c := s.c
	c.mu.Lock()
	if !s.readCancel {
		s.readCancel = true
		s.stopCode = code
		if !s.resetRecv && !(s.finalSize >= 0 && s.recvOff == uint64(s.finalSize)) {
			s.stopPending = true
		}
		c.onConsumed(s, s.recvHighest-s.readOff)
		s.readOff = s.recvHighest
		s.recvBuf, s.ooo = nil, nil
		signal(s.rnotify)
		c.maybeRemove(s)
	}
	c.mu.Unlock()
	c.kick()
}

func (s *Stream) sendDone() bool {
	// An acknowledged FIN is not enough: earlier data may still be
	// unacknowledged and need retransmitting.
	return s.resetAcked || (s.finAcked && len(s.sendBuf) == 0)
}

func (s *Stream) recvDone() bool {
	if !s.recv {
		return true
	}
	if s.resetRecv {
		return true
	}
	return s.finalSize >= 0 && s.readOff == uint64(s.finalSize)
}

// onAcked handles the acknowledgement of a STREAM frame.
func (s *Stream) onAcked(f sentFrame) {
	if f.n > 0 {
		s.sendAcked.add(f.off, f.off+f.n)
		nb := s.sendAcked.prefix(s.sendBase)
		if nb > s.sendBase {
			drop := nb - s.sendBase
			if drop > uint64(len(s.sendBuf)) {
				drop = uint64(len(s.sendBuf))
			}
			s.sendBuf = s.sendBuf[drop:]
			s.sendBase += drop
			s.sendAcked.removeBelow(s.sendBase)
			signal(s.wnotify)
		}
	}
	if f.fin {
		s.finAcked = true
	}
	if s.finAcked && s.sendBase == s.sendNext && len(s.sendBuf) == 0 {
		s.c.maybeRemove(s)
	}
}

// receive handles STREAM frame data.
func (s *Stream) receive(off uint64, data []byte, fin bool) error {
	c := s.c
	end := off + uint64(len(data))
	if s.finalSize >= 0 && (end > uint64(s.finalSize) || (fin && end != uint64(s.finalSize))) {
		return &TransportError{Code: FinalSizeError}
	}
	if fin {
		if end < s.recvHighest {
			return &TransportError{Code: FinalSizeError}
		}
		s.finalSize = int64(end)
	}
	if end > s.recvMax {
		return &TransportError{Code: FlowControlError, Reason: "stream data limit"}
	}
	if end > s.recvHighest {
		c.recvData += end - s.recvHighest
		s.recvHighest = end
		if c.recvData > c.recvMaxData {
			return &TransportError{Code: FlowControlError, Reason: "connection data limit"}
		}
	}
	if s.readCancel || s.resetRecv {
		c.onConsumed(s, s.recvHighest-s.readOff)
		s.readOff = s.recvHighest
		c.maybeRemove(s)
		return nil
	}
	if end > s.recvOff {
		if off <= s.recvOff {
			s.recvBuf = append(s.recvBuf, data[s.recvOff-off:]...)
			s.recvOff = end
			for len(s.ooo) > 0 && s.ooo[0].off <= s.recvOff {
				ch := s.ooo[0]
				s.ooo = s.ooo[1:]
				if e := ch.off + uint64(len(ch.data)); e > s.recvOff {
					s.recvBuf = append(s.recvBuf, ch.data[s.recvOff-ch.off:]...)
					s.recvOff = e
				}
			}
		} else {
			s.ooo = insertChunk(s.ooo, off, data)
			if len(s.ooo) > maxChunks {
				return &TransportError{Code: InternalError, Reason: "too many gaps in stream data"}
			}
		}
	}
	signal(s.rnotify)
	return nil
}

func (s *Stream) onReset(code, final uint64) error {
	c := s.c
	if s.finalSize >= 0 && uint64(s.finalSize) != final || final < s.recvHighest {
		return &TransportError{Code: FinalSizeError}
	}
	if final > s.recvMax {
		return &TransportError{Code: FlowControlError, Reason: "stream data limit"}
	}
	if final > s.recvHighest {
		c.recvData += final - s.recvHighest
		s.recvHighest = final
	}
	s.finalSize = int64(final)
	if s.resetRecv {
		return nil
	}
	// Data fully received before the reset is still delivered.
	if s.recvOff == final {
		return nil
	}
	s.resetRecv = true
	s.resetErr = &StreamError{StreamID: s.id, Code: code, Remote: true}
	c.onConsumed(s, s.recvHighest-s.readOff)
	s.readOff = s.recvHighest
	s.recvBuf, s.ooo = nil, nil
	s.stopPending = false
	signal(s.rnotify)
	return nil
}

// hasSendWork reports whether the stream has frames to send.
func (s *Stream) hasSendWork(connCredit uint64) bool {
	if s.resetPending || s.stopPending || s.msdPending {
		return true
	}
	if !s.send || s.resetCode != nil {
		return false
	}
	if len(s.sendLost) > 0 {
		return true
	}
	end := s.sendBase + uint64(len(s.sendBuf))
	if s.sendNext < end && s.sendNext < s.sendMax && connCredit > 0 {
		return true
	}
	return s.finQueued && !s.finSent && s.sendNext == end
}
