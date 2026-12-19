package jsonrpc

import (
	"context"
	"testing"
	"time"
)

// "params": null means no params, for requests and notifications alike
// (#568): LSP clients send it for shutdown and exit.
func TestJSONRPCParamsNull(t *testing.T) {
	notes := make(chan *Request, 1)
	h := HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		if req.Params != nil {
			t.Errorf("%s: Params = %q, want nil", req.Method, req.Params)
		}
		if req.ID == nil {
			notes <- req
			return nil, nil
		}
		return "ok", nil
	})
	_, r := jsonrpcRawPeer(t, &Options{Handler: h})
	r.send(`{"jsonrpc":"2.0","id":1,"method":"shutdown","params":null}`)
	jsonrpcSame(t, r.recv(), `{"jsonrpc":"2.0","id":1,"result":"ok"}`)
	r.send(`{"jsonrpc":"2.0","method":"exit","params":null}`)
	select {
	case req := <-notes:
		if req.Method != "exit" {
			t.Errorf("notification %q", req.Method)
		}
	case <-time.After(5 * time.Second):
		t.Fatal(`notification with "params": null never reached the Handler`)
	}
	// Other non-structured params are still refused.
	r.send(`{"jsonrpc":"2.0","id":2,"method":"m","params":3}`)
	jsonrpcSame(t, r.recv(), `{"jsonrpc":"2.0","id":2,"error":{"code":-32600,"message":"invalid request"}}`)
}
