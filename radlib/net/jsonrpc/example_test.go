package jsonrpc_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"

	"git.radon.win/radon/radlib-go/v2/net/jsonrpc"
)

// Two connected peers, each answering requests from the other. A real
// program would use a child process's stdin and stdout or a socket in
// place of net.Pipe.
func Example() {
	editorSide, serverSide := net.Pipe()
	ctx := context.Background()

	// The "server" answers "add", and while doing so asks the editor for
	// a setting.
	server := jsonrpc.New(serverSide, &jsonrpc.Options{
		Handler: jsonrpc.HandlerFunc(func(ctx context.Context, req *jsonrpc.Request) (any, error) {
			if req.Method != "add" {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "method not found"}
			}
			var scale int
			if err := req.Conn().Call(ctx, "config", []string{"scale"}, &scale); err != nil {
				return nil, err
			}
			var nums []int
			if err := json.Unmarshal(req.Params, &nums); err != nil {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: err.Error()}
			}
			sum := 0
			for _, n := range nums {
				sum += n
			}
			return sum * scale, nil
		}),
	})
	defer server.Close()

	editor := jsonrpc.New(editorSide, &jsonrpc.Options{
		Handler: jsonrpc.HandlerFunc(func(ctx context.Context, req *jsonrpc.Request) (any, error) {
			return 10, nil // every setting is 10
		}),
	})
	defer editor.Close()

	var sum int
	if err := editor.Call(ctx, "add", []int{1, 2, 3}, &sum); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(sum)

	err := editor.Call(ctx, "divide", nil, nil)
	fmt.Println(err)
	// Output:
	// 60
	// jsonrpc: method not found (code -32601)
}

// A batch sends several requests in one message.
func ExampleConn_Batch() {
	a, b := net.Pipe()
	server := jsonrpc.New(b, &jsonrpc.Options{
		Framing: jsonrpc.LineFraming,
		Handler: jsonrpc.HandlerFunc(func(ctx context.Context, req *jsonrpc.Request) (any, error) {
			return "hello " + req.Method, nil
		}),
	})
	defer server.Close()
	client := jsonrpc.New(a, &jsonrpc.Options{Framing: jsonrpc.LineFraming})
	defer client.Close()

	var r1, r2 string
	calls := []jsonrpc.BatchCall{
		{Method: "one", Result: &r1},
		{Method: "log", Params: map[string]string{"msg": "hi"}, Notify: true},
		{Method: "two", Result: &r2},
	}
	if err := client.Batch(context.Background(), calls); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(r1, calls[0].Err)
	fmt.Println(r2, calls[2].Err)
	// Output:
	// hello one <nil>
	// hello two <nil>
}

// What a call looks like on the wire with HeaderFraming, as used by
// language servers.
func ExampleHeaderFraming() {
	a, b := net.Pipe()
	client := jsonrpc.New(a, nil)
	defer client.Close()

	go client.Notify(context.Background(), "initialized", map[string]any{})

	r := bufio.NewReader(b)
	for i := 0; i < 2; i++ {
		line, _ := r.ReadString('\n')
		fmt.Printf("%q\n", line)
	}
	body := make([]byte, 52)
	io.ReadFull(r, body)
	fmt.Printf("%s\n", body)
	// Output:
	// "Content-Length: 52\r\n"
	// "\r\n"
	// {"jsonrpc":"2.0","method":"initialized","params":{}}
}
