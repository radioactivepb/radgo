package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
)

// Start sends a request and returns once it is written, without waiting
// for the response. Requests and notifications sent one after another
// from one goroutine reach the peer in that order, so a caller can send a
// notification and then a request that depends on it, and wait for the
// answer later or not at all.
//
// params and result are as for Call. result is written by the
// connection when the response arrives: read it only after Wait returns
// nil (or Done is closed).
//
// ctx governs the whole call. Start returns an error wrapping ctx.Err()
// when ctx is done before the write starts, and an error wrapping
// ErrClosed when the connection has ended. When ctx ends after the write
// but before the response, Wait returns an error wrapping ctx.Err() and
// Options.CancelMethod, if set, is sent. A write that has started blocks
// Start as it blocks Call.
func (c *Conn) Start(ctx context.Context, method string, params, result any) (*Pending, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("jsonrpc: %w", err)
	}
	p, err := marshalParams(params)
	if err != nil {
		return nil, err
	}
	id := c.nextID.Add(1)
	body, err := json.Marshal(outRequest{JSONRPC: "2.0", ID: &id, Method: method, Params: p})
	if err != nil {
		return nil, fmt.Errorf("jsonrpc: encoding request: %w", err)
	}
	key := strconv.FormatInt(id, 10)
	ch := make(chan *wireMsg, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, c.closedErr()
	}
	c.pending[key] = ch
	c.mu.Unlock()
	if err := c.write(ctx, body); err != nil {
		c.forget(key)
		return nil, err
	}
	pd := &Pending{done: make(chan struct{})}
	go pd.wait(c, ctx, method, key, ch, result)
	return pd, nil
}

// forget removes a pending response channel.
func (c *Conn) forget(key string) {
	c.mu.Lock()
	delete(c.pending, key)
	c.mu.Unlock()
}

// Pending is a request sent with Start that waits for its response. Its
// methods are safe for concurrent use.
type Pending struct {
	done chan struct{}
	err  error
}

// wait runs on its own goroutine until the response, ctx's end or the
// connection's end, whichever comes first.
func (p *Pending) wait(c *Conn, ctx context.Context, method, key string, ch chan *wireMsg, result any) {
	defer close(p.done)
	defer c.forget(key)
	select {
	case m := <-ch:
		p.err = decodeResult(m, result)
	case <-ctx.Done():
		select {
		case m := <-ch: // the response won the race
			p.err = decodeResult(m, result)
			return
		default:
		}
		p.err = fmt.Errorf("jsonrpc: %s: %w", method, ctx.Err())
		calls := []BatchCall{{Method: method}}
		c.abandon(calls, []string{key}, []chan *wireMsg{ch}, p.err)
	case <-c.closing:
		select {
		case m := <-ch:
			p.err = decodeResult(m, result)
		default:
			p.err = c.closedErr()
		}
	}
}

// Wait blocks until the response arrives, the ctx given to Start ends or
// the connection ends, and returns what Call would have returned: nil,
// the peer's *Error, an error decoding the result, an error wrapping
// ctx.Err(), or an error wrapping ErrClosed. Every call returns the same
// error.
func (p *Pending) Wait() error {
	<-p.done
	return p.err
}

// Done returns a channel that is closed when Wait would not block.
func (p *Pending) Done() <-chan struct{} { return p.done }
